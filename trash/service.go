package trash

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/afero"

	fberrors "github.com/filebrowser/filebrowser/v2/errors"
	"github.com/filebrowser/filebrowser/v2/users"
)

// Conflict resolution modes for restoring an item.
const (
	ConflictRename    = "rename"
	ConflictOverwrite = "overwrite"
	ConflictSkip      = "skip"
)

var (
	// ErrSkipped is returned by Restore when the target exists and the caller
	// asked to skip conflicting items.
	ErrSkipped = errors.New("restore skipped")
	// ErrScopeChanged is returned when the owner's scope changed since the item
	// was deleted, so restoring it to its original path would be ambiguous.
	ErrScopeChanged = errors.New("user scope changed since the item was deleted")
)

// Service moves files in and out of the trash directory and keeps the metadata
// store in sync. The trash directory is laid out as:
//
//	<trashPath>/u<userID>/<itemID>/data/<name>
//	<trashPath>/u<userID>/<itemID>/meta.json
//
// Keeping the payload under a dedicated data/ directory means a user file named
// meta.json can never collide with the sidecar metadata file.
type Service struct {
	path  string
	store *Storage
}

// NewService creates a trash service rooted at trashPath. An empty path or a
// nil store yields a disabled service.
func NewService(trashPath string, store *Storage) *Service {
	return &Service{path: trashPath, store: store}
}

// Enabled reports whether the service is usable.
func (s *Service) Enabled() bool {
	return s != nil && s.path != "" && s.store != nil
}

// Path returns the absolute trash directory.
func (s *Service) Path() string { return s.path }

func validID(id string) bool {
	if len(id) != 32 {
		return false
	}
	for _, c := range id {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

func newID() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func (s *Service) userDir(userID uint) string {
	return filepath.Join(s.path, fmt.Sprintf("u%d", userID))
}

func (s *Service) itemDir(item *Item) string {
	return filepath.Join(s.userDir(item.UserID), item.ID)
}

func (s *Service) payloadPath(item *Item) string {
	return filepath.Join(s.itemDir(item), "data", item.Name)
}

// Move moves the file or directory at virtualPath (relative to the user's
// scope) into the trash and records its metadata. retentionDays <= 0 keeps the
// item until it is purged manually.
func (s *Service) Move(user *users.User, virtualPath string, fileMode, dirMode fs.FileMode, retentionDays int, followExternal bool) (*Item, error) {
	if !s.Enabled() {
		return nil, errors.New("trash is not enabled")
	}

	virtualPath = path.Clean("/" + virtualPath)
	if virtualPath == "/" {
		return nil, fberrors.ErrPermissionDenied
	}

	src := user.FullPath(virtualPath)
	if !followExternal && !resolvesWithin(user.FullPath("/"), src) {
		return nil, os.ErrPermission
	}
	info, err := os.Lstat(src)
	if err != nil {
		return nil, err
	}

	id, err := newID()
	if err != nil {
		return nil, err
	}

	item := &Item{
		ID:           id,
		UserID:       user.ID,
		Username:     user.Username,
		Name:         path.Base(virtualPath),
		OriginalPath: virtualPath,
		Scope:        user.Scope,
		IsDir:        info.IsDir(),
		Size:         pathSize(src, info),
		DeletedAt:    time.Now().UTC(),
	}
	if retentionDays > 0 {
		item.ExpiresAt = item.DeletedAt.Add(time.Duration(retentionDays) * 24 * time.Hour).Unix()
	}

	dataDir := filepath.Join(s.itemDir(item), "data")
	if err := os.MkdirAll(dataDir, 0700); err != nil {
		return nil, err
	}

	dst := s.payloadPath(item)
	if err := movePath(src, dst, fileMode, dirMode); err != nil {
		_ = os.RemoveAll(s.itemDir(item))
		return nil, err
	}

	if err := s.store.Save(item); err != nil {
		// Put the file back so the delete fails cleanly.
		if rerr := movePath(dst, src, fileMode, dirMode); rerr != nil {
			log.Printf("trash: failed to roll back %s after metadata error: %v", virtualPath, rerr)
		}
		_ = os.RemoveAll(s.itemDir(item))
		return nil, err
	}

	s.writeMeta(item)
	return item, nil
}

func (s *Service) writeMeta(item *Item) {
	b, err := json.MarshalIndent(item, "", "  ")
	if err != nil {
		return
	}
	if err := os.WriteFile(filepath.Join(s.itemDir(item), "meta.json"), b, 0600); err != nil {
		log.Printf("trash: failed to write metadata sidecar for %s: %v", item.ID, err)
	}
}

// List returns the items in the trash. When all is false only the items owned
// by userID are returned.
func (s *Service) List(userID uint, all bool) ([]*Item, error) {
	if !s.Enabled() {
		return []*Item{}, nil
	}

	var (
		items []*Item
		err   error
	)
	if all {
		items, err = s.store.All()
	} else {
		items, err = s.store.FindByUserID(userID)
	}
	if errors.Is(err, fberrors.ErrNotExist) {
		return []*Item{}, nil
	}
	if err != nil {
		return nil, err
	}
	if items == nil {
		items = []*Item{}
	}
	return items, nil
}

// Get returns a single item by ID.
func (s *Service) Get(id string) (*Item, error) {
	if !s.Enabled() || !validID(id) {
		return nil, fberrors.ErrNotExist
	}
	return s.store.Get(id)
}

// RestoreOptions controls how an item is restored.
type RestoreOptions struct {
	// OnConflict is one of ConflictRename (default), ConflictOverwrite or
	// ConflictSkip.
	OnConflict string
	FileMode   fs.FileMode
	DirMode    fs.FileMode
	// Check is evaluated for the restore target and every path inside the
	// restored tree. A nil Check allows everything.
	Check func(virtualPath string) bool
	// FollowExternal mirrors the server's followExternalSymlinks setting. When
	// false the restore target's parent must resolve inside the user's scope.
	FollowExternal bool
}

// Restore moves an item from the trash back into the owner's filesystem. It
// returns the final virtual path of the restored file or directory.
func (s *Service) Restore(item *Item, user *users.User, opts RestoreOptions) (string, error) {
	if !s.Enabled() {
		return "", errors.New("trash is not enabled")
	}
	if item == nil || !validID(item.ID) || item.UserID != user.ID {
		return "", fberrors.ErrPermissionDenied
	}
	if item.Scope != user.Scope {
		return "", ErrScopeChanged
	}

	target := path.Clean("/" + item.OriginalPath)
	if target == "/" {
		return "", fberrors.ErrPermissionDenied
	}

	payload := s.payloadPath(item)
	if _, err := os.Lstat(payload); err != nil {
		if os.IsNotExist(err) {
			return "", fberrors.ErrNotExist
		}
		return "", err
	}

	// Check the target and every path in the restored tree against the rules.
	if opts.Check != nil {
		if err := s.checkTree(payload, target, opts.Check); err != nil {
			return "", err
		}
	}

	mode := opts.OnConflict
	if mode == "" {
		mode = ConflictRename
	}

	exists := pathExists(user.Fs, target)
	switch mode {
	case ConflictSkip:
		if exists {
			return "", ErrSkipped
		}
	case ConflictOverwrite:
		if exists {
			if err := user.Fs.RemoveAll(target); err != nil {
				return "", err
			}
		}
	case ConflictRename:
		if exists {
			target = uniquePath(user.Fs, target, opts.Check)
			if opts.Check != nil && !opts.Check(target) {
				return "", fberrors.ErrPermissionDenied
			}
		}
	default:
		return "", fberrors.ErrInvalidOption
	}

	if parent := path.Dir(target); parent != "/" {
		if err := user.Fs.MkdirAll(parent, opts.DirMode); err != nil {
			return "", err
		}
	}

	dst := user.FullPath(target)
	if !opts.FollowExternal && !resolvesWithin(user.FullPath("/"), dst) {
		return "", fberrors.ErrPermissionDenied
	}

	if err := movePath(payload, dst, opts.FileMode, opts.DirMode); err != nil {
		return "", err
	}

	if err := s.store.Delete(item.ID); err != nil {
		// Metadata could not be removed: put the payload back so the item stays
		// restorable.
		if rerr := movePath(dst, payload, opts.FileMode, opts.DirMode); rerr != nil {
			log.Printf("trash: failed to roll back restore of %s: %v", item.ID, rerr)
		}
		return "", err
	}

	_ = os.RemoveAll(s.itemDir(item))
	return target, nil
}

func (s *Service) checkTree(payload, target string, check func(string) bool) error {
	return filepath.WalkDir(payload, func(p string, _ fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, rerr := filepath.Rel(payload, p)
		if rerr != nil {
			return rerr
		}
		virtual := target
		if rel != "." {
			virtual = path.Join(target, filepath.ToSlash(rel))
		}
		if !check(virtual) {
			return fberrors.ErrPermissionDenied
		}
		return nil
	})
}

// Purge permanently removes one item from disk and metadata.
func (s *Service) Purge(item *Item) error {
	if !s.Enabled() || item == nil || !validID(item.ID) {
		return fberrors.ErrNotExist
	}
	if err := os.RemoveAll(s.itemDir(item)); err != nil {
		return err
	}
	return s.store.Delete(item.ID)
}

// Empty permanently removes every item owned by userID.
func (s *Service) Empty(userID uint) error {
	if !s.Enabled() {
		return nil
	}
	items, err := s.store.FindByUserID(userID)
	if errors.Is(err, fberrors.ErrNotExist) {
		items, err = nil, nil
	}
	if err != nil {
		return err
	}

	var errs []error
	for _, item := range items {
		if perr := s.Purge(item); perr != nil && !errors.Is(perr, fberrors.ErrNotExist) {
			errs = append(errs, perr)
		}
	}
	if len(errs) == 0 {
		_ = os.RemoveAll(s.userDir(userID))
	}
	return errors.Join(errs...)
}

// EmptyAll permanently removes every item in the trash, for all users.
func (s *Service) EmptyAll() error {
	if !s.Enabled() {
		return nil
	}
	items, err := s.store.All()
	if errors.Is(err, fberrors.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}

	var errs []error
	dirs := map[uint]struct{}{}
	for _, item := range items {
		dirs[item.UserID] = struct{}{}
		if perr := s.Purge(item); perr != nil && !errors.Is(perr, fberrors.ErrNotExist) {
			errs = append(errs, perr)
		}
	}
	if len(errs) == 0 {
		for userID := range dirs {
			_ = os.RemoveAll(s.userDir(userID))
		}
	}
	return errors.Join(errs...)
}

// PurgeExpired permanently removes items whose retention period has elapsed.
// It returns the number of purged items.
func (s *Service) PurgeExpired(now time.Time) (int, error) {
	if !s.Enabled() {
		return 0, nil
	}
	items, err := s.store.All()
	if errors.Is(err, fberrors.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}

	count := 0
	var errs []error
	for _, item := range items {
		if item.ExpiresAt > 0 && item.ExpiresAt <= now.Unix() {
			if perr := s.Purge(item); perr != nil {
				errs = append(errs, perr)
				continue
			}
			count++
		}
	}
	return count, errors.Join(errs...)
}

func pathExists(afs afero.Fs, p string) bool {
	if lstater, ok := afs.(afero.Lstater); ok {
		_, _, err := lstater.LstatIfPossible(p)
		return err == nil
	}
	_, err := afs.Stat(p)
	return err == nil
}

// uniquePath appends a (n) suffix to p until it no longer exists. When check is
// not nil, candidate names that the rules reject are skipped as well.
func uniquePath(afs afero.Fs, p string, check func(string) bool) string {
	dir, name := path.Split(p)
	ext := path.Ext(name)
	base := strings.TrimSuffix(name, ext)

	candidate := p
	for i := 1; ; i++ {
		if !pathExists(afs, candidate) && (check == nil || check(candidate)) {
			return candidate
		}
		candidate = path.Join(dir, fmt.Sprintf("%s(%d)%s", base, i, ext))
	}
}

func pathSize(p string, info os.FileInfo) int64 {
	if !info.IsDir() {
		return info.Size()
	}
	var total int64
	_ = filepath.WalkDir(p, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if !d.IsDir() {
			if fi, ierr := d.Info(); ierr == nil {
				total += fi.Size()
			}
		}
		return nil
	})
	return total
}

// resolvesWithin reports whether the parent of targetAbs resolves (following
// symlinks) to a directory inside scopeAbs.
func resolvesWithin(scopeAbs, targetAbs string) bool {
	root, err := filepath.EvalSymlinks(scopeAbs)
	if err != nil {
		return false
	}

	p := filepath.Dir(targetAbs)
	for {
		if _, err := os.Lstat(p); err == nil {
			break
		}
		parent := filepath.Dir(p)
		if parent == p {
			return false
		}
		p = parent
	}

	resolved, err := filepath.EvalSymlinks(p)
	if err != nil {
		return false
	}

	prefix := root
	if !strings.HasSuffix(prefix, string(filepath.Separator)) {
		prefix += string(filepath.Separator)
	}
	return resolved == root || strings.HasPrefix(resolved, prefix)
}

// movePath renames src to dst, falling back to a copy followed by removal when
// rename fails (for example when src and dst are on different volumes).
func movePath(src, dst string, fileMode, dirMode fs.FileMode) error {
	if err := os.Rename(src, dst); err == nil {
		return nil
	}

	if err := copyPath(src, dst, fileMode, dirMode); err != nil {
		_ = os.RemoveAll(dst)
		return err
	}
	return os.RemoveAll(src)
}

func copyPath(src, dst string, fileMode, dirMode fs.FileMode) error {
	info, err := os.Lstat(src)
	if err != nil {
		return err
	}

	mode := info.Mode()
	switch {
	case mode&os.ModeSymlink != 0:
		link, err := os.Readlink(src)
		if err != nil {
			return err
		}
		return os.Symlink(link, dst)
	case info.IsDir():
		if err := os.MkdirAll(dst, dirMode); err != nil {
			return err
		}
		entries, err := os.ReadDir(src)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			if err := copyPath(filepath.Join(src, entry.Name()), filepath.Join(dst, entry.Name()), fileMode, dirMode); err != nil {
				return err
			}
		}
		_ = os.Chmod(dst, mode.Perm())
		return nil
	default:
		in, err := os.Open(src)
		if err != nil {
			return err
		}
		defer in.Close()

		perm := mode.Perm()
		if perm == 0 {
			perm = fileMode
		}
		out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
		if err != nil {
			return err
		}
		if _, err := io.Copy(out, in); err != nil {
			_ = out.Close()
			return err
		}
		if err := out.Close(); err != nil {
			return err
		}
		_ = os.Chmod(dst, perm)
		_ = os.Chtimes(dst, info.ModTime(), info.ModTime())
		return nil
	}
}
