package db

import "context"

// Blob is a content-addressed blob row (for GC).
type Blob struct {
	SHA256    string
	Size      int64
	CreatedAt int64
}

// UpsertBlob records a blob; an existing row is left unchanged.
func (d *DB) UpsertBlob(ctx context.Context, sha256 string, size int64) error {
	_, err := d.ExecContext(ctx,
		`INSERT INTO blobs (sha256, size, created_at) VALUES (?, ?, ?)
		 ON CONFLICT(sha256) DO NOTHING`, sha256, size, now())
	return err
}

// GetBlob returns a blob row.
func (d *DB) GetBlob(ctx context.Context, sha256 string) (Blob, error) {
	var b Blob
	err := d.QueryRowContext(ctx, `SELECT sha256, size, created_at FROM blobs WHERE sha256 = ?`, sha256).
		Scan(&b.SHA256, &b.Size, &b.CreatedAt)
	return b, notFound(err)
}

// ListUnreferencedBlobs returns blobs not used by any version_file or page_file
// and created before olderThan (unix seconds), so fresh uploads are not
// collected mid-publish.
func (d *DB) ListUnreferencedBlobs(ctx context.Context, olderThan int64) ([]Blob, error) {
	rows, err := d.QueryContext(ctx,
		`SELECT sha256, size, created_at FROM blobs b
		 WHERE created_at < ? AND NOT EXISTS (SELECT 1 FROM version_files f WHERE f.blob_sha256 = b.sha256)
		   AND NOT EXISTS (SELECT 1 FROM page_files pf WHERE pf.blob_sha256 = b.sha256)
		 ORDER BY created_at`, olderThan)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Blob
	for rows.Next() {
		var b Blob
		if err := rows.Scan(&b.SHA256, &b.Size, &b.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// DeleteBlob removes the blob row (after the stored object is deleted).
func (d *DB) DeleteBlob(ctx context.Context, sha256 string) error {
	_, err := d.ExecContext(ctx, `DELETE FROM blobs WHERE sha256 = ?`, sha256)
	return err
}
