package db

import (
	"context"
	"database/sql"
)

// Audit actors that are not a token.
const (
	ActorWeb    = "web"    // the owner session (gallery, page bar)
	ActorSystem = "system" // the sweeper
)

// AuditEntry is an audit_log row. Details is a JSON object.
type AuditEntry struct {
	ID      int64
	At      int64
	Actor   string
	Action  string
	PageID  *int64
	Slug    string
	Details string
}

// InsertAudit adds one entry. At 0 = now; empty Details = "{}".
func (d *DB) InsertAudit(ctx context.Context, e AuditEntry) error {
	if e.At == 0 {
		e.At = now()
	}
	if e.Details == "" {
		e.Details = "{}"
	}
	_, err := d.ExecContext(ctx,
		`INSERT INTO audit_log (at, actor, action, page_id, slug, details) VALUES (?, ?, ?, ?, ?, ?)`,
		e.At, e.Actor, e.Action, ptrArg(e.PageID), e.Slug, e.Details)
	return err
}

// AuditQuery filters ListAudit. Slug "" = all; Before 0 = newest.
type AuditQuery struct {
	Slug   string
	Before int64 // only entries with id < Before
	Limit  int
}

// ListAudit returns entries newest first.
func (d *DB) ListAudit(ctx context.Context, q AuditQuery) ([]AuditEntry, error) {
	where, args := `WHERE 1=1`, []any{}
	if q.Slug != "" {
		where += ` AND slug = ?`
		args = append(args, q.Slug)
	}
	if q.Before > 0 {
		where += ` AND id < ?`
		args = append(args, q.Before)
	}
	if q.Limit <= 0 {
		q.Limit = 50
	}
	args = append(args, q.Limit)
	rows, err := d.QueryContext(ctx,
		`SELECT id, at, actor, action, page_id, slug, details FROM audit_log `+where+` ORDER BY id DESC LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AuditEntry
	for rows.Next() {
		var e AuditEntry
		var pid sql.NullInt64
		if err := rows.Scan(&e.ID, &e.At, &e.Actor, &e.Action, &pid, &e.Slug, &e.Details); err != nil {
			return nil, err
		}
		e.PageID = nullInt(pid)
		out = append(out, e)
	}
	return out, rows.Err()
}

// auditPagesTx records one system entry per page matching cond (a WHERE
// clause on pages) inside tx, before the sweeper changes those pages.
func auditPagesTx(ctx context.Context, tx *sql.Tx, at int64, action, details, cond string, args ...any) error {
	_, err := tx.ExecContext(ctx,
		`INSERT INTO audit_log (at, actor, action, page_id, slug, details)
		 SELECT ?, ?, ?, id, slug, ? FROM pages WHERE `+cond,
		append([]any{at, ActorSystem, action, details}, args...)...)
	return err
}
