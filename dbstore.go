package files

import (
	"bytes"
	"context"
	"fmt"
	"io"

	"gorm.io/gorm"

	"github.com/aosanya/mwanachama-backend-shared/spec"

	"github.com/aosanya/mwanachama-backend-files/models"
)

const MaxStoredBytes = 5 * 1024 * 1024

type DBStore struct {
	db  *gorm.DB
	st  *store
	now func() string
}

func NewDBStore(db *gorm.DB, s *spec.Spec) (*DBStore, error) {
	if db == nil {
		return nil, fmt.Errorf("NewDBStore: db must not be nil")
	}
	if s == nil {
		return nil, fmt.Errorf("NewDBStore: spec must not be nil")
	}
	st, err := newStore(db, s, map[string]any{roleStoredBytes: models.StoredBytes{}})
	if err != nil {
		return nil, fmt.Errorf("NewDBStore: %w", err)
	}
	return &DBStore{db: db, st: st, now: nowStamp}, nil
}

func (d *DBStore) Put(ctx context.Context, key string, r io.Reader) error {
	if !keyPattern.MatchString(key) {
		return fmt.Errorf("%w: %q", ErrInvalidKey, key)
	}
	content, err := io.ReadAll(io.LimitReader(r, MaxStoredBytes+1))
	if err != nil {
		return err
	}
	if len(content) > MaxStoredBytes {
		return fmt.Errorf("%w: the limit is %d bytes", ErrBytesTooLarge, MaxStoredBytes)
	}
	row := models.StoredBytes{ID: key, Content: content, Size: int64(len(content)), StoredAt: d.now()}
	cells, err := d.st.Row(roleStoredBytes, row)
	if err != nil {
		return err
	}
	return d.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := d.remove(tx, key); err != nil {
			return err
		}
		return tx.Table(d.st.Table(roleStoredBytes)).Create(cells).Error
	})
}

func (d *DBStore) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	if !keyPattern.MatchString(key) {
		return nil, fmt.Errorf("%w: %q", ErrInvalidKey, key)
	}
	var row models.StoredBytes
	q := d.st.Query(ctx, roleStoredBytes).Where("id = ?", key)
	if err := d.st.Take(q, roleStoredBytes, &row, ErrBytesNotFound); err != nil {
		return nil, err
	}
	return io.NopCloser(bytes.NewReader(row.Content)), nil
}

func (d *DBStore) Delete(ctx context.Context, key string) error {
	if !keyPattern.MatchString(key) {
		return fmt.Errorf("%w: %q", ErrInvalidKey, key)
	}
	return d.remove(d.db.WithContext(ctx), key)
}

func (d *DBStore) remove(tx *gorm.DB, key string) error {
	return tx.Table(d.st.Table(roleStoredBytes)).Where("id = ?", key).Delete(&struct{}{}).Error
}
