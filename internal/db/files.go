package db

import (
	"context"
)

// PageFile is a page_files row: one file stored by a page at run time (D45).
type PageFile struct {
	Name        string
	BlobSHA256  string
	Size        int64
	ContentType string
	CreatedAt   int64
	UpdatedAt   int64
}

const pageFileCols = `name, blob_sha256, size, content_type, created_at, updated_at`

func scanPageFile(s interface{ Scan(...any) error }) (PageFile, error) {
	var f PageFile
	err := s.Scan(&f.Name, &f.BlobSHA256, &f.Size, &f.ContentType, &f.CreatedAt, &f.UpdatedAt)
	return f, err
}

// GetPageFile returns one stored file of a page.
func (d *DB) GetPageFile(ctx context.Context, pageID int64, name string) (PageFile, error) {
	f, err := scanPageFile(d.QueryRowContext(ctx,
		`SELECT `+pageFileCols+` FROM page_files WHERE page_id = ? AND name = ?`, pageID, name))
	return f, notFound(err)
}

// ListPageFiles returns the stored files of a page, sorted by name.
func (d *DB) ListPageFiles(ctx context.Context, pageID int64) ([]PageFile, error) {
	rows, err := d.QueryContext(ctx,
		`SELECT `+pageFileCols+` FROM page_files WHERE page_id = ? ORDER BY name`, pageID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PageFile
	for rows.Next() {
		f, err := scanPageFile(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// PageFilesUsage returns the number of stored files of a page and their total size.
func (d *DB) PageFilesUsage(ctx context.Context, pageID int64) (count, bytes int64, err error) {
	err = d.QueryRowContext(ctx,
		`SELECT COUNT(*), COALESCE(SUM(size), 0) FROM page_files WHERE page_id = ?`, pageID).Scan(&count, &bytes)
	return count, bytes, err
}

// PutPageFile records a stored file (and its blob row) in one immediate write
// transaction; an existing name is replaced. maxPageBytes caps the total size
// of the page's stored files (<= 0 = no cap): over it the answer is ErrQuota.
// The caller has already written the blob.
func (d *DB) PutPageFile(ctx context.Context, pageID int64, f PageFile, maxPageBytes int64) (PageFile, error) {
	conn, err := d.Conn(ctx)
	if err != nil {
		return PageFile{}, err
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, `BEGIN IMMEDIATE`); err != nil {
		return PageFile{}, err
	}
	committed := false
	defer func() {
		if !committed {
			conn.ExecContext(context.Background(), `ROLLBACK`)
		}
	}()
	var oldSize, created int64
	err = conn.QueryRowContext(ctx, `SELECT size, created_at FROM page_files WHERE page_id = ? AND name = ?`,
		pageID, f.Name).Scan(&oldSize, &created)
	if err != nil && notFound(err) != ErrNotFound {
		return PageFile{}, err
	}
	t := now()
	// The blob row is kept even when the quota says no: the blob is already
	// written, and blob GC only finds blobs that have a row.
	if _, err := conn.ExecContext(ctx,
		`INSERT INTO blobs (sha256, size, created_at) VALUES (?, ?, ?) ON CONFLICT(sha256) DO NOTHING`,
		f.BlobSHA256, f.Size, t); err != nil {
		return PageFile{}, err
	}
	if maxPageBytes > 0 {
		var total int64
		if err := conn.QueryRowContext(ctx, `SELECT COALESCE(SUM(size), 0) FROM page_files WHERE page_id = ?`, pageID).Scan(&total); err != nil {
			return PageFile{}, err
		}
		if total-oldSize+f.Size > maxPageBytes {
			if _, err := conn.ExecContext(ctx, `COMMIT`); err != nil {
				return PageFile{}, err
			}
			committed = true
			return PageFile{}, ErrQuota
		}
	}
	if created == 0 {
		created = t
	}
	f.CreatedAt, f.UpdatedAt = created, t
	if _, err := conn.ExecContext(ctx,
		`INSERT INTO page_files (page_id, name, blob_sha256, size, content_type, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT (page_id, name) DO UPDATE SET blob_sha256 = excluded.blob_sha256, size = excluded.size,
		   content_type = excluded.content_type, updated_at = excluded.updated_at`,
		pageID, f.Name, f.BlobSHA256, f.Size, f.ContentType, created, t); err != nil {
		return PageFile{}, err
	}
	if _, err := conn.ExecContext(ctx, `COMMIT`); err != nil {
		return PageFile{}, err
	}
	committed = true
	return f, nil
}

// DeletePageFile removes one stored file; ErrNotFound if it does not exist.
// The blob is left for GC.
func (d *DB) DeletePageFile(ctx context.Context, pageID int64, name string) error {
	res, err := d.ExecContext(ctx, `DELETE FROM page_files WHERE page_id = ? AND name = ?`, pageID, name)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ClearPageFiles removes every stored file of a page and returns how many.
func (d *DB) ClearPageFiles(ctx context.Context, pageID int64) (int64, error) {
	res, err := d.ExecContext(ctx, `DELETE FROM page_files WHERE page_id = ?`, pageID)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
