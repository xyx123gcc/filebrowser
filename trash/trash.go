package trash

import (
	"time"

	fberrors "github.com/filebrowser/filebrowser/v2/errors"
)

// Item describes a file or directory that has been moved to the trash.
//
// The actual payload lives on disk under
// <trashPath>/u<userID>/<id>/data/<name>, next to a copy of the item
// metadata in <trashPath>/u<userID>/<id>/meta.json.
type Item struct {
	ID           string    `json:"id" storm:"id"`
	UserID       uint      `json:"userID" storm:"index"`
	Username     string    `json:"username"`
	Name         string    `json:"name"`
	OriginalPath string    `json:"originalPath"`
	Scope        string    `json:"scope"`
	IsDir        bool      `json:"isDir"`
	Size         int64     `json:"size"`
	DeletedAt    time.Time `json:"deletedAt"`
	// ExpiresAt is a Unix timestamp in seconds. Zero means the item is kept
	// until it is purged manually.
	ExpiresAt int64 `json:"expiresAt"`
}

// StorageBackend is the interface to implement for a trash metadata storage.
type StorageBackend interface {
	Save(item *Item) error
	Get(id string) (*Item, error)
	Delete(id string) error
	FindByUserID(userID uint) ([]*Item, error)
	All() ([]*Item, error)
}

// Storage wraps a StorageBackend.
type Storage struct {
	back StorageBackend
}

// NewStorage creates a trash storage from a backend.
func NewStorage(back StorageBackend) *Storage {
	return &Storage{back: back}
}

func (s *Storage) Save(item *Item) error {
	return s.back.Save(item)
}

func (s *Storage) Get(id string) (*Item, error) {
	item, err := s.back.Get(id)
	if err != nil {
		return nil, err
	}
	return item, nil
}

func (s *Storage) Delete(id string) error {
	return s.back.Delete(id)
}

func (s *Storage) FindByUserID(userID uint) ([]*Item, error) {
	items, err := s.back.FindByUserID(userID)
	if err != nil {
		return nil, err
	}
	return items, nil
}

func (s *Storage) All() ([]*Item, error) {
	items, err := s.back.All()
	if err != nil {
		return nil, err
	}
	return items, nil
}

// ErrNotExist is returned when a trash item cannot be found.
var ErrNotExist = fberrors.ErrNotExist
