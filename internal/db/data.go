package db

import (
	"context"
	"errors"
)

// Errors of PutData.
var (
	ErrPrecondition = errors.New("db: if-match failed")
	ErrQuota        = errors.New("db: page data quota exceeded")
)

// DataItem is a page_data row (value is JSON text).
type DataItem struct {
	Key       string
	Value     string
	UpdatedAt int64
}

// GetData returns one key of a page.
func (d *DB) GetData(ctx context.Context, pageID int64, key string) (DataItem, error) {
	var it DataItem
	err := d.QueryRowContext(ctx, `SELECT key, value, updated_at FROM page_data WHERE page_id = ? AND key = ?`, pageID, key).
		Scan(&it.Key, &it.Value, &it.UpdatedAt)
	return it, notFound(err)
}

// ListData returns the keys of a page that start with prefix, sorted by key (max 1000).
func (d *DB) ListData(ctx context.Context, pageID int64, prefix string) ([]DataItem, error) {
	rows, err := d.QueryContext(ctx,
		`SELECT key, value, updated_at FROM page_data WHERE page_id = ? AND substr(key, 1, ?) = ? ORDER BY key LIMIT 1000`,
		pageID, len(prefix), prefix)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []DataItem
	for rows.Next() {
		var it DataItem
		if err := rows.Scan(&it.Key, &it.Value, &it.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

// PutData upserts a key in one transaction. ifMatch (the previous updated_at;
// 0 = key must not exist) is checked when non-nil; maxPageBytes caps the sum of
// key and value bytes of the page (<= 0 = no cap).
func (d *DB) PutData(ctx context.Context, pageID int64, key, value string, ifMatch *int64, maxPageBytes int) (DataItem, error) {
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return DataItem{}, err
	}
	defer tx.Rollback()
	var oldAt int64
	var oldSize int
	err = tx.QueryRowContext(ctx, `SELECT updated_at, length(CAST(key AS BLOB)) + length(CAST(value AS BLOB)) FROM page_data WHERE page_id = ? AND key = ?`,
		pageID, key).Scan(&oldAt, &oldSize)
	exists := err == nil
	if err != nil && notFound(err) != ErrNotFound {
		return DataItem{}, err
	}
	if ifMatch != nil && ((!exists && *ifMatch != 0) || (exists && *ifMatch != oldAt)) {
		return DataItem{}, ErrPrecondition
	}
	if maxPageBytes > 0 {
		var total int
		if err := tx.QueryRowContext(ctx, `SELECT COALESCE(SUM(length(CAST(key AS BLOB)) + length(CAST(value AS BLOB))), 0) FROM page_data WHERE page_id = ?`, pageID).Scan(&total); err != nil {
			return DataItem{}, err
		}
		if total-oldSize+len(key)+len(value) > maxPageBytes {
			return DataItem{}, ErrQuota
		}
	}
	t := now()
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO page_data (page_id, key, value, updated_at) VALUES (?, ?, ?, ?)
		 ON CONFLICT (page_id, key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
		pageID, key, value, t); err != nil {
		return DataItem{}, err
	}
	if err := tx.Commit(); err != nil {
		return DataItem{}, err
	}
	return DataItem{Key: key, Value: value, UpdatedAt: t}, nil
}

// DeleteData removes one key; ErrNotFound if it does not exist. ifMatch as in PutData.
func (d *DB) DeleteData(ctx context.Context, pageID int64, key string, ifMatch *int64) error {
	q, args := `DELETE FROM page_data WHERE page_id = ? AND key = ?`, []any{pageID, key}
	if ifMatch != nil {
		it, err := d.GetData(ctx, pageID, key)
		if err != nil {
			return err
		}
		if it.UpdatedAt != *ifMatch {
			return ErrPrecondition
		}
	}
	res, err := d.ExecContext(ctx, q, args...)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ClearData removes every key of a page and returns how many.
func (d *DB) ClearData(ctx context.Context, pageID int64) (int64, error) {
	res, err := d.ExecContext(ctx, `DELETE FROM page_data WHERE page_id = ?`, pageID)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
