package fbhttp

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"sort"
	"strconv"

	"github.com/gorilla/mux"

	fberrors "github.com/filebrowser/filebrowser/v2/errors"
	"github.com/filebrowser/filebrowser/v2/trash"
	"github.com/filebrowser/filebrowser/v2/users"
)

const (
	trashDefaultPageSize = 100
	trashMaxPageSize     = 500
)

type trashListResponse struct {
	Items         []*trash.Item `json:"items"`
	Total         int           `json:"total"`
	RetentionDays int           `json:"retentionDays"`
}

type trashRestoreRequest struct {
	IDs        []string `json:"ids"`
	OnConflict string   `json:"onConflict"`
}

type trashIDsRequest struct {
	IDs []string `json:"ids"`
}

type trashEmptyRequest struct {
	UserID uint `json:"userID"`
	All    bool `json:"all"`
}

type trashResult struct {
	ID     string `json:"id"`
	Status string `json:"status"`
	Path   string `json:"path,omitempty"`
	Error  string `json:"error,omitempty"`
}

type trashResultsResponse struct {
	Results []trashResult `json:"results"`
}

func canManageTrash(u *users.User) bool {
	return u.Perm.Delete || u.Perm.Admin
}

// checkRulesForUser evaluates the global and the given user's rules for a
// virtual path. It is used when an admin restores an item owned by another
// user, where d.Check would evaluate the admin's rules instead of the owner's.
func (d *data) checkRulesForUser(u *users.User, p string) bool {
	p = slashClean(p)
	if d.isTrashVirtualPath(p) {
		return false
	}

	allow := true
	for _, rule := range d.settings.Rules {
		if rule.Matches(p, d.server.CaseInsensitiveFs) {
			allow = rule.Allow
		}
	}
	for _, rule := range u.Rules {
		if rule.Matches(p, d.server.CaseInsensitiveFs) {
			allow = rule.Allow
		}
	}
	return allow
}

var trashListHandler = withUser(func(w http.ResponseWriter, r *http.Request, d *data) (int, error) {
	if !canManageTrash(d.user) {
		return http.StatusForbidden, nil
	}

	all := r.URL.Query().Get("all") == "1" || r.URL.Query().Get("all") == "true"
	if all && !d.user.Perm.Admin {
		return http.StatusForbidden, nil
	}

	items, err := d.trash.List(d.user.ID, all)
	if err != nil {
		return http.StatusInternalServerError, err
	}

	sort.SliceStable(items, func(i, j int) bool {
		return items[i].DeletedAt.After(items[j].DeletedAt)
	})

	total := len(items)
	page := 1
	if v, perr := strconv.Atoi(r.URL.Query().Get("page")); perr == nil && v > 0 {
		page = v
	}
	pageSize := trashDefaultPageSize
	if v, perr := strconv.Atoi(r.URL.Query().Get("pageSize")); perr == nil && v > 0 {
		pageSize = v
	}
	if pageSize > trashMaxPageSize {
		pageSize = trashMaxPageSize
	}

	start := (page - 1) * pageSize
	if start > total {
		start = total
	}
	end := start + pageSize
	if end > total {
		end = total
	}

	retention := 0
	if d.settings.Trash != nil {
		retention = d.settings.Trash.RetentionDays
	}

	return renderJSON(w, r, &trashListResponse{
		Items:         items[start:end],
		Total:         total,
		RetentionDays: retention,
	})
})

var trashRestoreHandler = withUser(func(w http.ResponseWriter, r *http.Request, d *data) (int, error) {
	if !d.user.Perm.Delete && !d.user.Perm.Admin {
		return http.StatusForbidden, nil
	}
	if !d.user.Perm.Create && !d.user.Perm.Admin {
		return http.StatusForbidden, nil
	}

	req := &trashRestoreRequest{}
	if err := json.NewDecoder(r.Body).Decode(req); err != nil {
		return http.StatusBadRequest, err
	}
	if len(req.IDs) == 0 {
		return http.StatusBadRequest, fberrors.ErrInvalidRequestParams
	}

	mode := req.OnConflict
	if mode == "" {
		mode = trash.ConflictRename
	}
	switch mode {
	case trash.ConflictRename, trash.ConflictSkip:
	case trash.ConflictOverwrite:
		if !d.user.Perm.Modify && !d.user.Perm.Admin {
			return http.StatusForbidden, nil
		}
	default:
		return http.StatusBadRequest, fberrors.ErrInvalidOption
	}

	results := make([]trashResult, 0, len(req.IDs))
	for _, id := range req.IDs {
		results = append(results, d.restoreTrashItem(id, mode))
	}

	return renderJSON(w, r, &trashResultsResponse{Results: results})
})

func (d *data) restoreTrashItem(id, mode string) trashResult {
	res := trashResult{ID: id}

	item, err := d.trash.Get(id)
	if err != nil {
		if errors.Is(err, fberrors.ErrNotExist) {
			res.Status = "notFound"
			return res
		}
		res.Status = "error"
		res.Error = err.Error()
		return res
	}

	if item.UserID != d.user.ID && !d.user.Perm.Admin {
		res.Status = "notFound"
		return res
	}

	owner := d.user
	if item.UserID != d.user.ID {
		owner, err = d.store.Users.Get(d.server.Root, d.server.FollowExternalSymlinks, item.UserID)
		if err != nil {
			res.Status = "error"
			res.Error = err.Error()
			return res
		}
	}

	check := func(p string) bool {
		return d.checkRulesForUser(owner, p)
	}

	restored, err := d.trash.Restore(item, owner, trash.RestoreOptions{
		OnConflict:     mode,
		FileMode:       d.settings.FileMode,
		DirMode:        d.settings.DirMode,
		Check:          check,
		FollowExternal: d.server.FollowExternalSymlinks,
	})
	if err != nil {
		switch {
		case errors.Is(err, trash.ErrSkipped):
			res.Status = "skipped"
		case errors.Is(err, trash.ErrScopeChanged):
			res.Status = "scopeChanged"
			res.Error = err.Error()
		case errors.Is(err, fberrors.ErrNotExist), os.IsNotExist(err):
			res.Status = "notFound"
		case os.IsPermission(err), errors.Is(err, fberrors.ErrPermissionDenied):
			res.Status = "forbidden"
			res.Error = err.Error()
		default:
			res.Status = "error"
			res.Error = err.Error()
		}
		return res
	}

	res.Status = "restored"
	res.Path = restored
	return res
}

var trashPurgeHandler = withUser(func(w http.ResponseWriter, r *http.Request, d *data) (int, error) {
	if !canManageTrash(d.user) {
		return http.StatusForbidden, nil
	}

	req := &trashIDsRequest{}
	if err := json.NewDecoder(r.Body).Decode(req); err != nil {
		return http.StatusBadRequest, err
	}
	if len(req.IDs) == 0 {
		return http.StatusBadRequest, fberrors.ErrInvalidRequestParams
	}

	results := make([]trashResult, 0, len(req.IDs))
	for _, id := range req.IDs {
		results = append(results, d.purgeTrashItem(id))
	}

	return renderJSON(w, r, &trashResultsResponse{Results: results})
})

var trashDeleteHandler = withUser(func(w http.ResponseWriter, r *http.Request, d *data) (int, error) {
	if !canManageTrash(d.user) {
		return http.StatusForbidden, nil
	}

	id := mux.Vars(r)["id"]
	res := d.purgeTrashItem(id)
	switch res.Status {
	case "purged":
		return http.StatusNoContent, nil
	case "notFound":
		return http.StatusNotFound, nil
	case "forbidden":
		return http.StatusForbidden, nil
	default:
		return http.StatusInternalServerError, errors.New(res.Error)
	}
})

func (d *data) purgeTrashItem(id string) trashResult {
	res := trashResult{ID: id}

	item, err := d.trash.Get(id)
	if err != nil {
		if errors.Is(err, fberrors.ErrNotExist) {
			res.Status = "notFound"
			return res
		}
		res.Status = "error"
		res.Error = err.Error()
		return res
	}

	if item.UserID != d.user.ID && !d.user.Perm.Admin {
		res.Status = "notFound"
		return res
	}

	if err := d.trash.Purge(item); err != nil {
		if errors.Is(err, fberrors.ErrNotExist) {
			res.Status = "notFound"
			return res
		}
		res.Status = "error"
		res.Error = err.Error()
		return res
	}

	res.Status = "purged"
	return res
}

var trashEmptyHandler = withUser(func(w http.ResponseWriter, r *http.Request, d *data) (int, error) {
	if !canManageTrash(d.user) {
		return http.StatusForbidden, nil
	}

	req := &trashEmptyRequest{}
	if r.Body != nil {
		if err := json.NewDecoder(r.Body).Decode(req); err != nil && !errors.Is(err, io.EOF) {
			return http.StatusBadRequest, err
		}
	}

	if req.All {
		if !d.user.Perm.Admin {
			return http.StatusForbidden, nil
		}
		if err := d.trash.EmptyAll(); err != nil {
			return http.StatusInternalServerError, err
		}
		return http.StatusNoContent, nil
	}

	targetUserID := d.user.ID
	if req.UserID != 0 && req.UserID != d.user.ID {
		if !d.user.Perm.Admin {
			return http.StatusForbidden, nil
		}
		targetUserID = req.UserID
	}

	if err := d.trash.Empty(targetUserID); err != nil {
		return http.StatusInternalServerError, err
	}
	return http.StatusNoContent, nil
})
