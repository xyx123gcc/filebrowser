package bolt

import (
	"errors"

	"github.com/asdine/storm/v3"
	"github.com/asdine/storm/v3/q"

	fberrors "github.com/filebrowser/filebrowser/v2/errors"
	"github.com/filebrowser/filebrowser/v2/trash"
)

type trashBackend struct {
	db *storm.DB
}

func (t trashBackend) Save(item *trash.Item) error {
	return t.db.Save(item)
}

func (t trashBackend) Get(id string) (*trash.Item, error) {
	var v trash.Item
	err := t.db.One("ID", id, &v)
	if errors.Is(err, storm.ErrNotFound) {
		return nil, fberrors.ErrNotExist
	}
	if err != nil {
		return nil, err
	}
	return &v, nil
}

func (t trashBackend) Delete(id string) error {
	err := t.db.DeleteStruct(&trash.Item{ID: id})
	if errors.Is(err, storm.ErrNotFound) {
		return nil
	}
	return err
}

func (t trashBackend) FindByUserID(userID uint) ([]*trash.Item, error) {
	var v []*trash.Item
	err := t.db.Select(q.Eq("UserID", userID)).Find(&v)
	if errors.Is(err, storm.ErrNotFound) {
		return nil, fberrors.ErrNotExist
	}
	if err != nil {
		return nil, err
	}
	return v, nil
}

func (t trashBackend) All() ([]*trash.Item, error) {
	var v []*trash.Item
	err := t.db.All(&v)
	if errors.Is(err, storm.ErrNotFound) {
		return nil, fberrors.ErrNotExist
	}
	if err != nil {
		return nil, err
	}
	return v, nil
}
