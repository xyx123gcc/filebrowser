package trash

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/spf13/afero"

	fberrors "github.com/filebrowser/filebrowser/v2/errors"
	"github.com/filebrowser/filebrowser/v2/files"
	"github.com/filebrowser/filebrowser/v2/users"
)

type memBackend struct {
	mu    sync.Mutex
	items map[string]*Item
}

func newMemBackend() *memBackend {
	return &memBackend{items: map[string]*Item{}}
}

func (m *memBackend) Save(item *Item) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := *item
	m.items[item.ID] = &cp
	return nil
}

func (m *memBackend) Get(id string) (*Item, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	item, ok := m.items[id]
	if !ok {
		return nil, fberrors.ErrNotExist
	}
	cp := *item
	return &cp, nil
}

func (m *memBackend) Delete(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.items, id)
	return nil
}

func (m *memBackend) FindByUserID(userID uint) ([]*Item, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []*Item
	for _, item := range m.items {
		if item.UserID == userID {
			cp := *item
			out = append(out, &cp)
		}
	}
	return out, nil
}

func (m *memBackend) All() ([]*Item, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []*Item
	for _, item := range m.items {
		cp := *item
		out = append(out, &cp)
	}
	return out, nil
}

func newTestEnv(t *testing.T) (*Service, *users.User, string, string) {
	t.Helper()
	scope := t.TempDir()
	trashDir := t.TempDir()
	u := &users.User{
		ID:       1,
		Username: "alice",
		Scope:    ".",
		Fs:       files.NewFs(afero.NewOsFs(), scope, false),
	}
	svc := NewService(trashDir, NewStorage(newMemBackend()))
	return svc, u, scope, trashDir
}

func writeFile(t *testing.T, base, rel, content string) string {
	t.Helper()
	p := filepath.Join(base, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func readFile(t *testing.T, base, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(base, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func exists(base, rel string) bool {
	_, err := os.Lstat(filepath.Join(base, filepath.FromSlash(rel)))
	return err == nil
}

func TestMoveAndRestoreWithRenameConflict(t *testing.T) {
	svc, u, scope, _ := newTestEnv(t)
	writeFile(t, scope, "docs/hello.txt", "old-content")

	item, err := svc.Move(u, "/docs/hello.txt", 0o640, 0o750, 30, false)
	if err != nil {
		t.Fatalf("Move: %v", err)
	}
	if item.OriginalPath != "/docs/hello.txt" || item.Name != "hello.txt" || item.IsDir {
		t.Fatalf("unexpected item: %+v", item)
	}
	if item.Size != int64(len("old-content")) {
		t.Fatalf("size = %d", item.Size)
	}
	if item.ExpiresAt <= time.Now().Unix() {
		t.Fatalf("expected future expiry, got %d", item.ExpiresAt)
	}
	if exists(scope, "docs/hello.txt") {
		t.Fatal("source still exists after Move")
	}
	if _, err := os.Stat(filepath.Join(svc.Path(), "u1", item.ID, "meta.json")); err != nil {
		t.Fatalf("meta sidecar missing: %v", err)
	}

	items, err := svc.List(u.ID, false)
	if err != nil || len(items) != 1 {
		t.Fatalf("List = %v, %v", items, err)
	}

	// Recreate the original path so restoring must pick a new name.
	writeFile(t, scope, "docs/hello.txt", "new-content")
	restored, err := svc.Restore(item, u, RestoreOptions{
		OnConflict: ConflictRename,
		FileMode:   0o640,
		DirMode:    0o750,
	})
	if err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if restored != "/docs/hello(1).txt" {
		t.Fatalf("restored path = %q", restored)
	}
	if got := readFile(t, scope, "docs/hello(1).txt"); got != "old-content" {
		t.Fatalf("restored content = %q", got)
	}
	if got := readFile(t, scope, "docs/hello.txt"); got != "new-content" {
		t.Fatalf("existing file was modified: %q", got)
	}
	if _, err := svc.Get(item.ID); !errors.Is(err, fberrors.ErrNotExist) {
		t.Fatalf("metadata not removed after restore: %v", err)
	}
	if _, err := os.Stat(filepath.Join(svc.Path(), "u1", item.ID)); !os.IsNotExist(err) {
		t.Fatalf("trash payload dir not removed after restore: %v", err)
	}
}

func TestRestoreRecreatesParentAndChecksScope(t *testing.T) {
	svc, u, scope, _ := newTestEnv(t)
	writeFile(t, scope, "nested/dir/file.txt", "data")

	item, err := svc.Move(u, "/nested/dir/file.txt", 0o640, 0o750, 0, false)
	if err != nil {
		t.Fatal(err)
	}
	if item.ExpiresAt != 0 {
		t.Fatalf("retention 0 should not expire, got %d", item.ExpiresAt)
	}
	if err := os.RemoveAll(filepath.Join(scope, "nested")); err != nil {
		t.Fatal(err)
	}

	restored, err := svc.Restore(item, u, RestoreOptions{FileMode: 0o640, DirMode: 0o750})
	if err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if restored != "/nested/dir/file.txt" || readFile(t, scope, "nested/dir/file.txt") != "data" {
		t.Fatalf("restore failed: %q", restored)
	}

	writeFile(t, scope, "again.txt", "x")
	item2, err := svc.Move(u, "/again.txt", 0o640, 0o750, 0, false)
	if err != nil {
		t.Fatal(err)
	}
	u.Scope = "./changed"
	if _, err := svc.Restore(item2, u, RestoreOptions{}); !errors.Is(err, ErrScopeChanged) {
		t.Fatalf("expected ErrScopeChanged, got %v", err)
	}
}

func TestRestoreConflictModesAndRuleCheck(t *testing.T) {
	svc, u, scope, _ := newTestEnv(t)
	writeFile(t, scope, "a.txt", "from-trash")
	item, err := svc.Move(u, "/a.txt", 0o640, 0o750, 0, false)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, scope, "a.txt", "existing")

	if _, err := svc.Restore(item, u, RestoreOptions{OnConflict: ConflictSkip}); !errors.Is(err, ErrSkipped) {
		t.Fatalf("expected ErrSkipped, got %v", err)
	}
	if _, err := svc.Get(item.ID); err != nil {
		t.Fatalf("skipped item should stay in trash: %v", err)
	}

	deny := func(string) bool { return false }
	if _, err := svc.Restore(item, u, RestoreOptions{Check: deny}); !errors.Is(err, fberrors.ErrPermissionDenied) {
		t.Fatalf("expected permission denied by rule check, got %v", err)
	}

	restored, err := svc.Restore(item, u, RestoreOptions{OnConflict: ConflictOverwrite, FileMode: 0o640, DirMode: 0o750})
	if err != nil {
		t.Fatalf("overwrite restore: %v", err)
	}
	if restored != "/a.txt" || readFile(t, scope, "a.txt") != "from-trash" {
		t.Fatalf("overwrite restore result: %q", restored)
	}
}

func TestMoveDirectoryPurgeEmptyAndExpiry(t *testing.T) {
	svc, u, scope, trashDir := newTestEnv(t)
	writeFile(t, scope, "dir/sub/one.txt", "12345")
	writeFile(t, scope, "dir/two.txt", "678")

	item, err := svc.Move(u, "/dir", 0o640, 0o750, 0, false)
	if err != nil {
		t.Fatal(err)
	}
	if !item.IsDir || item.Size != 8 {
		t.Fatalf("dir item = %+v", item)
	}
	if exists(scope, "dir") {
		t.Fatal("directory still exists after Move")
	}

	if err := svc.Purge(item); err != nil {
		t.Fatalf("Purge: %v", err)
	}
	if _, err := os.Stat(filepath.Join(trashDir, "u1", item.ID)); !os.IsNotExist(err) {
		t.Fatalf("payload dir still exists after purge: %v", err)
	}

	// Empty only removes the requested user's items.
	writeFile(t, scope, "mine.txt", "mine")
	writeFile(t, scope, "other.txt", "other")
	if _, err := svc.Move(u, "/mine.txt", 0o640, 0o750, 0, false); err != nil {
		t.Fatal(err)
	}
	other := &users.User{ID: 2, Username: "bob", Scope: ".", Fs: u.Fs}
	if _, err := svc.Move(other, "/other.txt", 0o640, 0o750, 0, false); err != nil {
		t.Fatal(err)
	}
	if err := svc.Empty(u.ID); err != nil {
		t.Fatalf("Empty: %v", err)
	}
	if items, _ := svc.List(u.ID, false); len(items) != 0 {
		t.Fatalf("user trash not empty: %+v", items)
	}
	if items, _ := svc.List(other.ID, false); len(items) != 1 {
		t.Fatalf("other user's trash should remain: %+v", items)
	}

	// Expiry: only items past their ExpiresAt are purged.
	writeFile(t, scope, "old.txt", "old")
	old, err := svc.Move(u, "/old.txt", 0o640, 0o750, 30, false)
	if err != nil {
		t.Fatal(err)
	}
	if count, err := svc.PurgeExpired(time.Now()); err != nil || count != 0 {
		t.Fatalf("nothing should be expired yet: count=%d err=%v", count, err)
	}
	if count, err := svc.PurgeExpired(time.Unix(old.ExpiresAt+1, 0)); err != nil || count != 1 {
		t.Fatalf("expired item should be purged: count=%d err=%v", count, err)
	}
	if _, err := svc.Get(old.ID); !errors.Is(err, fberrors.ErrNotExist) {
		t.Fatalf("expired item metadata still present: %v", err)
	}

	if err := svc.EmptyAll(); err != nil {
		t.Fatalf("EmptyAll: %v", err)
	}
	if items, _ := svc.List(0, true); len(items) != 0 {
		t.Fatalf("all trash should be empty: %+v", items)
	}
}

func TestRestoreRejectsItemOwnedByAnotherUser(t *testing.T) {
	svc, u, scope, _ := newTestEnv(t)
	writeFile(t, scope, "x.txt", "x")
	item, err := svc.Move(u, "/x.txt", 0o640, 0o750, 0, false)
	if err != nil {
		t.Fatal(err)
	}
	other := &users.User{ID: 2, Username: "bob", Scope: ".", Fs: u.Fs}
	if _, err := svc.Restore(item, other, RestoreOptions{}); !errors.Is(err, fberrors.ErrPermissionDenied) {
		t.Fatalf("expected permission denied, got %v", err)
	}
	if err := svc.Purge(item); err != nil {
		t.Fatal(err)
	}
}
