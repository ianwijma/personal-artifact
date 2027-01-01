package db

import (
	"context"
	"errors"
	"strings"
)

// ErrSlugTaken is returned by PublishVersion when a new page's slug exists.
var ErrSlugTaken = errors.New("db: slug taken")

// PageQuery selects pages for ListPagesQuery.
type PageQuery struct {
	Tag     string
	Query   string // substring of slug, title or a tag
	Account string // label of the creating token; "owner" = created by the owner
	Trashed bool
	// Sort: "" or "updated" = newest update first; "created" = newest page first;
	// "views" = most views; "views30" = most views since ViewsFrom; "viewed" = last
	// viewed; "size" = largest current version; "disk" = largest total of all
	// versions plus stored files; "title" = A to Z; "expires" = expires soonest.
	Sort      string
	ViewsFrom string // first day (2006-01-02) counted by Sort "views30"
	Limit     int    // 0 = no limit
	Offset    int
}

// ListPagesQuery lists pages, most recently updated first unless Sort says otherwise.
func (d *DB) ListPagesQuery(ctx context.Context, f PageQuery) ([]Page, error) {
	where := []string{"trashed_at IS NULL"}
	if f.Trashed {
		where[0] = "trashed_at IS NOT NULL"
	}
	var args []any
	if f.Tag != "" {
		where = append(where, "id IN (SELECT page_id FROM page_tags WHERE tag = ?)")
		args = append(args, f.Tag)
	}
	if f.Query != "" {
		where = append(where, "(slug LIKE ? ESCAPE '\\' OR title LIKE ? ESCAPE '\\' OR id IN (SELECT page_id FROM page_tags WHERE tag LIKE ? ESCAPE '\\'))")
		like := "%" + escapeLike(f.Query) + "%"
		args = append(args, like, like, like)
	}
	if f.Account == "owner" {
		where = append(where, "created_by_token IS NULL")
	} else if f.Account != "" {
		where = append(where, "created_by_token IN (SELECT id FROM tokens WHERE label = ?)")
		args = append(args, f.Account)
	}
	order := "updated_at DESC, id DESC"
	switch f.Sort {
	case "created":
		order = "created_at DESC, id DESC"
	case "views":
		order = "views_total DESC, updated_at DESC, id DESC"
	case "viewed":
		order = "last_viewed_at IS NULL, last_viewed_at DESC, id DESC"
	case "views30":
		order = `(SELECT COALESCE(SUM(d.views), 0) FROM page_views_daily d WHERE d.page_id = pages.id AND d.day >= ?) DESC,
			updated_at DESC, id DESC`
		args = append(args, f.ViewsFrom)
	case "size":
		order = `(SELECT v.size_bytes FROM versions v WHERE v.page_id = pages.id AND v.number = pages.current_version) DESC,
			updated_at DESC, id DESC`
	case "disk": // the same sums as VersionsUsage and the page's stored files
		order = `(SELECT COALESCE(SUM(b.size), 0) FROM (SELECT DISTINCT f.blob_sha256, f.size
				FROM versions v JOIN version_files f ON f.version_id = v.id WHERE v.page_id = pages.id) b)
			+ (SELECT COALESCE(SUM(s.size), 0) FROM page_files s WHERE s.page_id = pages.id) DESC,
			updated_at DESC, id DESC`
	case "title":
		order = "title COLLATE NOCASE, id DESC"
	case "expires":
		order = "expires_at IS NULL, expires_at, updated_at DESC, id DESC"
	}
	q := `SELECT ` + pageCols + ` FROM pages WHERE ` + strings.Join(where, " AND ") + ` ORDER BY ` + order
	if f.Limit > 0 {
		q += " LIMIT ? OFFSET ?"
		args = append(args, f.Limit, f.Offset)
	}
	rows, err := d.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Page
	for rows.Next() {
		p, err := scanPage(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// CountVersions returns the number of versions of a page.
func (d *DB) CountVersions(ctx context.Context, pageID int64) (int, error) {
	var n int
	err := d.QueryRowContext(ctx, `SELECT COUNT(*) FROM versions WHERE page_id = ?`, pageID).Scan(&n)
	return n, err
}

// VersionsUsage returns the total size of all versions of a page. Versions share
// identical files on disk, so each distinct file counts once.
func (d *DB) VersionsUsage(ctx context.Context, pageID int64) (int64, error) {
	var n int64
	err := d.QueryRowContext(ctx, `SELECT COALESCE(SUM(size), 0) FROM (
		SELECT DISTINCT f.blob_sha256, f.size FROM versions v JOIN version_files f ON f.version_id = v.id WHERE v.page_id = ?)`,
		pageID).Scan(&n)
	return n, err
}

// PublishParams is one publish or rollback, stored in a single transaction.
type PublishParams struct {
	PageID    int64  // 0 = create the page first
	Slug      string // for a new page
	PageTitle string // for a new page, or when SetTitle
	SetTitle  bool   // update the title of an existing page
	TokenID   *int64
	Version   Version // PageID is overwritten
	Files     []VersionFile
	Tags      *[]string // nil = leave tags alone
}

// PublishVersion records blobs, the version, its files and tags and points the
// page at the new version, all in one transaction. For a new page the page row
// is inserted first (ErrSlugTaken on a duplicate slug). Returns the page id and
// the stored version.
func (d *DB) PublishVersion(ctx context.Context, p PublishParams) (int64, Version, error) {
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return 0, Version{}, err
	}
	defer tx.Rollback()
	t := now()
	pageID := p.PageID
	if pageID == 0 {
		var tok any
		if p.TokenID != nil {
			tok = *p.TokenID
		}
		res, err := tx.ExecContext(ctx,
			`INSERT INTO pages (slug, title, created_at, updated_at, created_by_token, updated_by_token)
			 VALUES (?, ?, ?, ?, ?, ?)`, p.Slug, p.PageTitle, t, t, tok, tok)
		if err != nil {
			if strings.Contains(err.Error(), "UNIQUE constraint failed") {
				return 0, Version{}, ErrSlugTaken
			}
			return 0, Version{}, err
		}
		if pageID, err = res.LastInsertId(); err != nil {
			return 0, Version{}, err
		}
	}
	for _, f := range p.Files {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO blobs (sha256, size, created_at) VALUES (?, ?, ?) ON CONFLICT(sha256) DO NOTHING`,
			f.BlobSHA256, f.Size, t); err != nil {
			return 0, Version{}, err
		}
	}
	v := p.Version
	v.PageID = pageID
	v.CreatedAt = t
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(number), 0) + 1 FROM versions WHERE page_id = ?`, pageID).Scan(&v.Number); err != nil {
		return 0, Version{}, err
	}
	res, err := tx.ExecContext(ctx,
		`INSERT INTO versions (page_id, number, manifest_hash, kind, entry, title, size_bytes, file_count, token_id, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		v.PageID, v.Number, v.ManifestHash, v.Kind, v.Entry, v.Title, v.SizeBytes, v.FileCount, ptrArg(v.TokenID), v.CreatedAt)
	if err != nil {
		return 0, Version{}, err
	}
	if v.ID, err = res.LastInsertId(); err != nil {
		return 0, Version{}, err
	}
	for _, f := range p.Files {
		role := f.Role
		if role == "" {
			role = "source"
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO version_files (version_id, path, blob_sha256, size, content_type, role) VALUES (?, ?, ?, ?, ?, ?)`,
			v.ID, f.Path, f.BlobSHA256, f.Size, f.ContentType, role); err != nil {
			return 0, Version{}, err
		}
	}
	sets, args := "current_version = ?, updated_at = ?", []any{v.Number, t}
	if p.SetTitle {
		sets += ", title = ?"
		args = append(args, p.PageTitle)
	}
	if p.TokenID != nil {
		sets += ", updated_by_token = ?"
		args = append(args, *p.TokenID)
	}
	args = append(args, pageID)
	if _, err := tx.ExecContext(ctx, `UPDATE pages SET `+sets+` WHERE id = ?`, args...); err != nil {
		return 0, Version{}, err
	}
	if p.Tags != nil {
		if _, err := tx.ExecContext(ctx, `DELETE FROM page_tags WHERE page_id = ?`, pageID); err != nil {
			return 0, Version{}, err
		}
		for _, tag := range *p.Tags {
			if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO page_tags (page_id, tag) VALUES (?, ?)`, pageID, tag); err != nil {
				return 0, Version{}, err
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, Version{}, err
	}
	return pageID, v, nil
}

// RestoreTrashedPage takes a page out of the trash (spec section 9): clears
// trashed_at and trash_reason, and also expires_at when the reason was
// "expired". ErrNotFound if the page is missing or not trashed.
func (d *DB) RestoreTrashedPage(ctx context.Context, id int64) error {
	res, err := d.ExecContext(ctx,
		`UPDATE pages SET expires_at = CASE WHEN trash_reason = 'expired' THEN NULL ELSE expires_at END,
		   last_viewed_at = CASE WHEN trash_reason = 'idle' THEN ? ELSE last_viewed_at END,
		   trashed_at = NULL, trash_reason = NULL, updated_at = ?
		 WHERE id = ? AND trashed_at IS NOT NULL`, now(), now(), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
