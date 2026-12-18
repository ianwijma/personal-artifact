package db

import (
	"context"
	"database/sql"
	"strings"
)

// Share modes.
const (
	SharePrivate  = "private"
	ShareLink     = "link"
	SharePassword = "password"
	SharePublic   = "public"
)

// Trash reasons.
const (
	TrashManual  = "manual"
	TrashExpired = "expired"
	TrashIdle    = "idle"
)

// Server features a page can be given (D47): what lets page code store things
// on the server. Off by default, one switch each. Device features (microphone)
// have no switch: the app asks the visitor instead (D48).
const (
	PermData  = "data"  // pa.data, the key-value store
	PermFiles = "files" // pa.files, file storage
)

// Permissions lists every known server feature.
var Permissions = []string{PermData, PermFiles}

// Page is a pages row.
type Page struct {
	ID             int64
	Slug           string
	Title          string
	CurrentVersion int64
	ShareMode      string
	PasswordHash   string
	ShareEpoch     int64
	ExpiresAt      *int64
	IdleExempt     bool
	TrashedAt      *int64
	TrashReason    string
	LastViewedAt   *int64
	CreatedAt      int64
	UpdatedAt      int64
	CreatedByToken *int64
	UpdatedByToken *int64

	// M4
	ShareExpiresAt *int64 // link mode only
	ViewsTotal     int64

	// M5
	ViewerComments bool

	// Allow is the page's server features, space separated (D47), e.g. "data files".
	Allow string
	// File storage limits in MB (D46); nil = the server default.
	FilesMaxFileMB *int64
	FilesMaxPageMB *int64
}

// Allows reports whether the server feature is on for the page.
func (p Page) Allows(perm string) bool {
	for _, a := range strings.Fields(p.Allow) {
		if a == perm {
			return true
		}
	}
	return false
}

const pageCols = `id, slug, title, current_version, share_mode, password_hash, share_epoch,
	expires_at, idle_exempt, trashed_at, trash_reason, last_viewed_at, created_at, updated_at,
	created_by_token, updated_by_token, share_expires_at, views_total, viewer_comments,
	allow, files_max_file_mb, files_max_page_mb`

func scanPage(s interface{ Scan(...any) error }) (Page, error) {
	var p Page
	var expires, trashed, viewed, cby, uby, shareExp, maxFile, maxPage sql.NullInt64
	var reason sql.NullString
	var idle, vc int
	if err := s.Scan(&p.ID, &p.Slug, &p.Title, &p.CurrentVersion, &p.ShareMode, &p.PasswordHash,
		&p.ShareEpoch, &expires, &idle, &trashed, &reason, &viewed, &p.CreatedAt, &p.UpdatedAt,
		&cby, &uby, &shareExp, &p.ViewsTotal, &vc, &p.Allow, &maxFile, &maxPage); err != nil {
		return Page{}, err
	}
	p.FilesMaxFileMB, p.FilesMaxPageMB = nullInt(maxFile), nullInt(maxPage)
	p.ViewerComments = vc != 0
	p.ShareExpiresAt = nullInt(shareExp)
	p.ExpiresAt, p.TrashedAt, p.LastViewedAt = nullInt(expires), nullInt(trashed), nullInt(viewed)
	p.CreatedByToken, p.UpdatedByToken = nullInt(cby), nullInt(uby)
	p.IdleExempt = idle != 0
	p.TrashReason = reason.String
	return p, nil
}

// CreatePage inserts a page (share_mode private, no version yet) and returns its id.
// A duplicate slug returns an error from SQLite (unique constraint).
func (d *DB) CreatePage(ctx context.Context, slug, title string, tokenID *int64) (int64, error) {
	t := now()
	res, err := d.ExecContext(ctx,
		`INSERT INTO pages (slug, title, created_at, updated_at, created_by_token, updated_by_token)
		 VALUES (?, ?, ?, ?, ?, ?)`, slug, title, t, t, ptrArg(tokenID), ptrArg(tokenID))
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// GetPageBySlug returns the page including trashed ones.
func (d *DB) GetPageBySlug(ctx context.Context, slug string) (Page, error) {
	p, err := scanPage(d.QueryRowContext(ctx, `SELECT `+pageCols+` FROM pages WHERE slug = ?`, slug))
	return p, notFound(err)
}

// GetPageByID returns the page including trashed ones.
func (d *DB) GetPageByID(ctx context.Context, id int64) (Page, error) {
	p, err := scanPage(d.QueryRowContext(ctx, `SELECT `+pageCols+` FROM pages WHERE id = ?`, id))
	return p, notFound(err)
}

// PageFilter selects pages for ListPages. Zero value = live (not trashed) pages.
type PageFilter struct {
	Tag     string // exact tag
	Query   string // substring of slug or title
	Trashed bool   // list trashed pages instead of live ones
	Limit   int    // 0 = no limit
	Offset  int
}

// ListPages returns pages, most recently updated first.
func (d *DB) ListPages(ctx context.Context, f PageFilter) ([]Page, error) {
	var where []string
	var args []any
	if f.Trashed {
		where = append(where, "trashed_at IS NOT NULL")
	} else {
		where = append(where, "trashed_at IS NULL")
	}
	if f.Tag != "" {
		where = append(where, "id IN (SELECT page_id FROM page_tags WHERE tag = ?)")
		args = append(args, f.Tag)
	}
	if f.Query != "" {
		where = append(where, "(slug LIKE ? ESCAPE '\\' OR title LIKE ? ESCAPE '\\')")
		like := "%" + escapeLike(f.Query) + "%"
		args = append(args, like, like)
	}
	q := `SELECT ` + pageCols + ` FROM pages WHERE ` + strings.Join(where, " AND ") + ` ORDER BY updated_at DESC, id DESC`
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

func escapeLike(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(s)
}

// PagePatch lists the fields UpdatePage changes. Nil / false means "leave alone".
type PagePatch struct {
	Title          *string
	CurrentVersion *int64
	ShareMode      *string
	PasswordHash   *string
	BumpEpoch      bool // share_epoch += 1 (any share change)
	ExpiresAt      *int64
	ClearExpiresAt bool
	IdleExempt     *bool
	UpdatedByToken *int64

	ShareExpiresAt      *int64
	ClearShareExpiresAt bool

	ViewerComments *bool

	Allow *string // space separated permissions

	// File storage limits in MB; Clear* puts the server default back.
	FilesMaxFileMB      *int64
	ClearFilesMaxFileMB bool
	FilesMaxPageMB      *int64
	ClearFilesMaxPageMB bool
}

// Empty reports whether the patch changes no page setting (UpdatedByToken aside).
func (p PagePatch) Empty() bool {
	q := p
	q.UpdatedByToken = nil
	return q == PagePatch{}
}

// UpdatePage applies the patch and bumps updated_at.
func (d *DB) UpdatePage(ctx context.Context, id int64, p PagePatch) error {
	sets := []string{"updated_at = ?"}
	args := []any{now()}
	add := func(col string, v any) {
		sets = append(sets, col+" = ?")
		args = append(args, v)
	}
	if p.Title != nil {
		add("title", *p.Title)
	}
	if p.CurrentVersion != nil {
		add("current_version", *p.CurrentVersion)
	}
	if p.ShareMode != nil {
		add("share_mode", *p.ShareMode)
	}
	if p.PasswordHash != nil {
		add("password_hash", *p.PasswordHash)
	}
	if p.BumpEpoch {
		sets = append(sets, "share_epoch = share_epoch + 1")
	}
	if p.ClearExpiresAt {
		sets = append(sets, "expires_at = NULL")
	} else if p.ExpiresAt != nil {
		add("expires_at", *p.ExpiresAt)
	}
	if p.ClearShareExpiresAt {
		sets = append(sets, "share_expires_at = NULL")
	} else if p.ShareExpiresAt != nil {
		add("share_expires_at", *p.ShareExpiresAt)
	}
	if p.IdleExempt != nil {
		v := 0
		if *p.IdleExempt {
			v = 1
		}
		add("idle_exempt", v)
	}
	if p.ViewerComments != nil {
		v := 0
		if *p.ViewerComments {
			v = 1
		}
		add("viewer_comments", v)
	}
	if p.Allow != nil {
		add("allow", *p.Allow)
	}
	if p.ClearFilesMaxFileMB {
		sets = append(sets, "files_max_file_mb = NULL")
	} else if p.FilesMaxFileMB != nil {
		add("files_max_file_mb", *p.FilesMaxFileMB)
	}
	if p.ClearFilesMaxPageMB {
		sets = append(sets, "files_max_page_mb = NULL")
	} else if p.FilesMaxPageMB != nil {
		add("files_max_page_mb", *p.FilesMaxPageMB)
	}
	if p.UpdatedByToken != nil {
		add("updated_by_token", *p.UpdatedByToken)
	}
	args = append(args, id)
	res, err := d.ExecContext(ctx, `UPDATE pages SET `+strings.Join(sets, ", ")+` WHERE id = ?`, args...)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// TrashPage moves a page to the trash with a reason (manual/expired/idle).
func (d *DB) TrashPage(ctx context.Context, id int64, reason string) error {
	t := now()
	res, err := d.ExecContext(ctx,
		`UPDATE pages SET trashed_at = ?, trash_reason = ?, updated_at = ? WHERE id = ?`, t, reason, t, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// TouchPageViewed sets last_viewed_at (callers throttle).
func (d *DB) TouchPageViewed(ctx context.Context, id int64, at int64) error {
	_, err := d.ExecContext(ctx, `UPDATE pages SET last_viewed_at = ? WHERE id = ?`, at, id)
	return err
}

// DeletePage purges the page row. versions, version_files and page_tags go with it
// through ON DELETE CASCADE. Blobs are left for GC.
func (d *DB) DeletePage(ctx context.Context, id int64) error {
	res, err := d.ExecContext(ctx, `DELETE FROM pages WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// SetPageTags replaces the tag set of a page.
func (d *DB) SetPageTags(ctx context.Context, pageID int64, tags []string) error {
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM page_tags WHERE page_id = ?`, pageID); err != nil {
		return err
	}
	for _, tag := range tags {
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO page_tags (page_id, tag) VALUES (?, ?)`, pageID, tag); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ListPageTags returns the tags of a page, sorted.
func (d *DB) ListPageTags(ctx context.Context, pageID int64) ([]string, error) {
	rows, err := d.QueryContext(ctx, `SELECT tag FROM page_tags WHERE page_id = ? ORDER BY tag`, pageID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}
