package files

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"gorm.io/gorm"
)

func (m *fileManager) DeleteFile(ctx context.Context, fileID string) (File, error) {
	if strings.TrimSpace(fileID) == "" {
		return File{}, fmt.Errorf("%w: a file id is required", ErrInvalidFile)
	}
	held, err := m.GetFile(ctx, fileID)
	if errors.Is(err, ErrFileNotFound) {
		return File{}, ErrFileGone
	}
	if err != nil {
		return File{}, err
	}
	versions, err := m.ListVersions(ctx, fileID)
	if err != nil {
		return File{}, err
	}
	for _, v := range versions {
		if v.StorageKey == "" {
			continue
		}
		if err := m.bytes.Delete(ctx, v.StorageKey); err != nil {
			return File{}, fmt.Errorf("DeleteFile: version %d: %w", v.Number, err)
		}
	}
	err = m.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Table(m.st.Table(roleVersion)).Where("file_id = ?", fileID).Delete(&struct{}{}).Error; err != nil {
			return err
		}
		res := tx.Table(m.st.Table(roleFile)).Where("id = ?", fileID).Delete(&struct{}{})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected != 1 {
			return ErrFileGone
		}
		return nil
	})
	if err != nil {
		if errors.Is(err, ErrFileGone) {
			return File{}, err
		}
		return File{}, fmt.Errorf("DeleteFile: %w", err)
	}
	return held, nil
}
