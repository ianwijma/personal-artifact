package db

import (
	"context"
	"database/sql"
)

// Comment is a comments row. Anchor is raw JSON ("" = whole-page comment).
type Comment struct {
	ID            int64
	PageID        int64
	VersionNumber int64
	ParentID      *int64
	AuthorKind    string // owner, agent, viewer
	AuthorLabel   string
	Body          string
	Anchor        string
	State         string // open, resolved
	CreatedAt     int64
	UpdatedAt     int64
}

const commentCols = `id, page_id, version_number, parent_id, author_kind, author_label, body, anchor, state, created_at, updated_at`

func scanComment(s interface{ Scan(...any) error }) (Comment, error) {
	var c Comment
	var parent sql.NullInt64
	var anchor sql.NullString
	if err := s.Scan(&c.ID, &c.PageID, &c.VersionNumber, &parent, &c.AuthorKind, &c.AuthorLabel,
		&c.Body, &anchor, &c.State, &c.CreatedAt, &c.UpdatedAt); err != nil {
		return Comment{}, err
	}
	c.ParentID = nullInt(parent)
	c.Anchor = anchor.String
	return c, nil
}

// CreateComment inserts a comment (state open) and returns it.
func (d *DB) CreateComment(ctx context.Context, c Comment) (Comment, error) {
	t := now()
	var anchor any
	if c.Anchor != "" {
		anchor = c.Anchor
	}
	res, err := d.ExecContext(ctx,
		`INSERT INTO comments (page_id, version_number, parent_id, author_kind, author_label, body, anchor, state, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, 'open', ?, ?)`,
		c.PageID, c.VersionNumber, ptrArg(c.ParentID), c.AuthorKind, c.AuthorLabel, c.Body, anchor, t, t)
	if err != nil {
		return Comment{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Comment{}, err
	}
	return d.GetComment(ctx, id)
}

// GetComment returns one comment.
func (d *DB) GetComment(ctx context.Context, id int64) (Comment, error) {
	c, err := scanComment(d.QueryRowContext(ctx, `SELECT `+commentCols+` FROM comments WHERE id = ?`, id))
	return c, notFound(err)
}

// ListComments returns all comments of a page, oldest first (threads flattened).
func (d *DB) ListComments(ctx context.Context, pageID int64) ([]Comment, error) {
	rows, err := d.QueryContext(ctx, `SELECT `+commentCols+` FROM comments WHERE page_id = ? ORDER BY created_at, id`, pageID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Comment
	for rows.Next() {
		c, err := scanComment(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// UpdateComment changes state and/or body (nil = leave alone).
func (d *DB) UpdateComment(ctx context.Context, id int64, state, body *string) error {
	sets, args := "updated_at = ?", []any{now()}
	if state != nil {
		sets += ", state = ?"
		args = append(args, *state)
	}
	if body != nil {
		sets += ", body = ?"
		args = append(args, *body)
	}
	args = append(args, id)
	res, err := d.ExecContext(ctx, `UPDATE comments SET `+sets+` WHERE id = ?`, args...)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteComment removes a comment; replies go with it (ON DELETE CASCADE).
func (d *DB) DeleteComment(ctx context.Context, id int64) error {
	res, err := d.ExecContext(ctx, `DELETE FROM comments WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
