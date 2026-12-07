package db

import (
	"context"
	"database/sql"
)

// Version is a versions row.
type Version struct {
	ID           int64
	PageID       int64
	Number       int64
	ManifestHash string
	Kind         string // html, markdown, site
	Entry        string
	Title        string
	SizeBytes    int64
	FileCount    int64
	TokenID      *int64
	CreatedAt    int64
}

// VersionFile is a version_files row.
type VersionFile struct {
	VersionID   int64
	Path        string
	BlobSHA256  string
	Size        int64
	ContentType string
	Role        string // source or rendered
}

const versionCols = `id, page_id, number, manifest_hash, kind, entry, title, size_bytes, file_count, token_id, created_at`

func scanVersion(s interface{ Scan(...any) error }) (Version, error) {
	var v Version
	var tok sql.NullInt64
	if err := s.Scan(&v.ID, &v.PageID, &v.Number, &v.ManifestHash, &v.Kind, &v.Entry, &v.Title,
		&v.SizeBytes, &v.FileCount, &tok, &v.CreatedAt); err != nil {
		return Version{}, err
	}
	v.TokenID = nullInt(tok)
	return v, nil
}

// CreateVersion inserts the next version (max(number)+1, starting at 1) for the
// page and returns the stored row. ID, Number and CreatedAt are assigned here.
// It does not touch pages.current_version.
func (d *DB) CreateVersion(ctx context.Context, v Version) (Version, error) {
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return Version{}, err
	}
	defer tx.Rollback()
	var next int64
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(number), 0) + 1 FROM versions WHERE page_id = ?`, v.PageID).Scan(&next); err != nil {
		return Version{}, err
	}
	v.Number = next
	v.CreatedAt = now()
	res, err := tx.ExecContext(ctx,
		`INSERT INTO versions (page_id, number, manifest_hash, kind, entry, title, size_bytes, file_count, token_id, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		v.PageID, v.Number, v.ManifestHash, v.Kind, v.Entry, v.Title, v.SizeBytes, v.FileCount, ptrArg(v.TokenID), v.CreatedAt)
	if err != nil {
		return Version{}, err
	}
	if v.ID, err = res.LastInsertId(); err != nil {
		return Version{}, err
	}
	return v, tx.Commit()
}

// GetVersion returns version number n of a page.
func (d *DB) GetVersion(ctx context.Context, pageID, number int64) (Version, error) {
	v, err := scanVersion(d.QueryRowContext(ctx,
		`SELECT `+versionCols+` FROM versions WHERE page_id = ? AND number = ?`, pageID, number))
	return v, notFound(err)
}

// LatestVersion returns the highest-numbered version of a page.
func (d *DB) LatestVersion(ctx context.Context, pageID int64) (Version, error) {
	v, err := scanVersion(d.QueryRowContext(ctx,
		`SELECT `+versionCols+` FROM versions WHERE page_id = ? ORDER BY number DESC LIMIT 1`, pageID))
	return v, notFound(err)
}

// ListVersions returns all versions of a page, newest first.
func (d *DB) ListVersions(ctx context.Context, pageID int64) ([]Version, error) {
	rows, err := d.QueryContext(ctx,
		`SELECT `+versionCols+` FROM versions WHERE page_id = ? ORDER BY number DESC`, pageID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Version
	for rows.Next() {
		v, err := scanVersion(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// InsertVersionFiles stores the file rows of a version in one transaction.
// Each file's VersionID is overwritten with versionID.
func (d *DB) InsertVersionFiles(ctx context.Context, versionID int64, files []VersionFile) error {
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stmt, err := tx.PrepareContext(ctx,
		`INSERT INTO version_files (version_id, path, blob_sha256, size, content_type, role) VALUES (?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, f := range files {
		role := f.Role
		if role == "" {
			role = "source"
		}
		if _, err := stmt.ExecContext(ctx, versionID, f.Path, f.BlobSHA256, f.Size, f.ContentType, role); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ListVersionFiles returns the files of a version ordered by path.
func (d *DB) ListVersionFiles(ctx context.Context, versionID int64) ([]VersionFile, error) {
	rows, err := d.QueryContext(ctx,
		`SELECT version_id, path, blob_sha256, size, content_type, role FROM version_files
		 WHERE version_id = ? ORDER BY path`, versionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []VersionFile
	for rows.Next() {
		var f VersionFile
		if err := rows.Scan(&f.VersionID, &f.Path, &f.BlobSHA256, &f.Size, &f.ContentType, &f.Role); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// GetVersionFile returns one file of a version.
func (d *DB) GetVersionFile(ctx context.Context, versionID int64, path string) (VersionFile, error) {
	var f VersionFile
	err := d.QueryRowContext(ctx,
		`SELECT version_id, path, blob_sha256, size, content_type, role FROM version_files
		 WHERE version_id = ? AND path = ?`, versionID, path).
		Scan(&f.VersionID, &f.Path, &f.BlobSHA256, &f.Size, &f.ContentType, &f.Role)
	return f, notFound(err)
}
