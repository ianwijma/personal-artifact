package db

import (
	"context"
	"fmt"
)

// SweepExpirePages trashes untrashed pages whose expires_at <= nowUnix with
// reason expired. Returns the number of pages changed.
func (d *DB) SweepExpirePages(ctx context.Context, nowUnix int64) (int64, error) {
	res, err := d.ExecContext(ctx,
		`UPDATE pages SET trashed_at = ?, trash_reason = ?, updated_at = ?
		 WHERE trashed_at IS NULL AND expires_at IS NOT NULL AND expires_at <= ?`,
		nowUnix, TrashExpired, nowUnix, nowUnix)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// SweepIdlePages trashes untrashed, non-exempt pages without expiry whose last
// view (or creation) is before cutoff, with reason idle.
func (d *DB) SweepIdlePages(ctx context.Context, nowUnix, cutoff int64) (int64, error) {
	res, err := d.ExecContext(ctx,
		`UPDATE pages SET trashed_at = ?, trash_reason = ?, updated_at = ?
		 WHERE trashed_at IS NULL AND expires_at IS NULL AND idle_exempt = 0
		   AND COALESCE(last_viewed_at, created_at) < ?`,
		nowUnix, TrashIdle, nowUnix, cutoff)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// SweepPurgePages deletes pages trashed before cutoff. Versions, files and
// tags go through ON DELETE CASCADE.
func (d *DB) SweepPurgePages(ctx context.Context, cutoff int64) (int64, error) {
	res, err := d.ExecContext(ctx, `DELETE FROM pages WHERE trashed_at IS NOT NULL AND trashed_at < ?`, cutoff)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// DeleteBlobIfUnreferenced deletes the blob row only when no version_file or
// page_file still uses it. Reports whether a row was deleted.
func (d *DB) DeleteBlobIfUnreferenced(ctx context.Context, sha256 string) (bool, error) {
	res, err := d.ExecContext(ctx,
		`DELETE FROM blobs WHERE sha256 = ?
		 AND NOT EXISTS (SELECT 1 FROM version_files f WHERE f.blob_sha256 = blobs.sha256)
		 AND NOT EXISTS (SELECT 1 FROM page_files pf WHERE pf.blob_sha256 = blobs.sha256)`, sha256)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// VacuumInto writes a consistent copy of the database to path (must not exist).
func (d *DB) VacuumInto(ctx context.Context, path string) error {
	if _, err := d.ExecContext(ctx, `VACUUM INTO ?`, path); err != nil {
		return fmt.Errorf("db: vacuum into: %w", err)
	}
	return nil
}
