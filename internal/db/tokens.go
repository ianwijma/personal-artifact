package db

import (
	"context"
	"database/sql"
)

// Token is an API token row. Only the sha256 hash is stored.
type Token struct {
	ID         int64
	Label      string
	Prefix     string
	Hash       string
	CreatedAt  int64
	LastUsedAt *int64
	RevokedAt  *int64
}

const tokenCols = `id, label, prefix, hash, created_at, last_used_at, revoked_at`

func scanToken(s interface{ Scan(...any) error }) (Token, error) {
	var t Token
	var used, revoked sql.NullInt64
	if err := s.Scan(&t.ID, &t.Label, &t.Prefix, &t.Hash, &t.CreatedAt, &used, &revoked); err != nil {
		return Token{}, err
	}
	t.LastUsedAt, t.RevokedAt = nullInt(used), nullInt(revoked)
	return t, nil
}

// CreateToken inserts a token and returns its id. Label must be unique.
func (d *DB) CreateToken(ctx context.Context, label, prefix, hash string) (int64, error) {
	res, err := d.ExecContext(ctx,
		`INSERT INTO tokens (label, prefix, hash, created_at) VALUES (?, ?, ?, ?)`,
		label, prefix, hash, now())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// GetTokenByHash returns the token with the given hash (revoked or not).
func (d *DB) GetTokenByHash(ctx context.Context, hash string) (Token, error) {
	t, err := scanToken(d.QueryRowContext(ctx, `SELECT `+tokenCols+` FROM tokens WHERE hash = ?`, hash))
	return t, notFound(err)
}

// GetTokenByLabel returns the token with the given label.
func (d *DB) GetTokenByLabel(ctx context.Context, label string) (Token, error) {
	t, err := scanToken(d.QueryRowContext(ctx, `SELECT `+tokenCols+` FROM tokens WHERE label = ?`, label))
	return t, notFound(err)
}

// ListTokens returns all tokens, oldest first.
func (d *DB) ListTokens(ctx context.Context) ([]Token, error) {
	rows, err := d.QueryContext(ctx, `SELECT `+tokenCols+` FROM tokens ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Token
	for rows.Next() {
		t, err := scanToken(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// RevokeToken marks a token revoked by label. ErrNotFound if no such label.
func (d *DB) RevokeToken(ctx context.Context, label string) error {
	res, err := d.ExecContext(ctx,
		`UPDATE tokens SET revoked_at = COALESCE(revoked_at, ?) WHERE label = ?`, now(), label)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// TouchToken sets last_used_at.
func (d *DB) TouchToken(ctx context.Context, id int64) error {
	_, err := d.ExecContext(ctx, `UPDATE tokens SET last_used_at = ? WHERE id = ?`, now(), id)
	return err
}
