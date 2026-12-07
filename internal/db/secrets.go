package db

import (
	"context"
	"errors"
)

// ErrExists is returned by CreateSecret when the name is taken.
var ErrExists = errors.New("db: already exists")

// Secret is a secrets row. Ciphertext and Nonce hold the encrypted value; it
// is never decrypted outside the proxy.
type Secret struct {
	ID             int64
	Name           string
	Ciphertext     []byte
	Nonce          []byte
	UpstreamBase   string
	InjectKind     string // header, query
	InjectName     string
	InjectTemplate string
	RatePerMin     int
	CreatedAt      int64
	UpdatedAt      int64
}

const secretCols = `id, name, ciphertext, nonce, upstream_base, inject_kind, inject_name, inject_template, rate_per_min, created_at, updated_at`

func scanSecret(s interface{ Scan(...any) error }) (Secret, error) {
	var x Secret
	err := s.Scan(&x.ID, &x.Name, &x.Ciphertext, &x.Nonce, &x.UpstreamBase, &x.InjectKind, &x.InjectName,
		&x.InjectTemplate, &x.RatePerMin, &x.CreatedAt, &x.UpdatedAt)
	return x, err
}

// CreateSecret inserts a secret; ErrExists if the name is taken.
func (d *DB) CreateSecret(ctx context.Context, s Secret) (Secret, error) {
	if _, err := d.GetSecretByName(ctx, s.Name); err == nil {
		return Secret{}, ErrExists
	} else if !errors.Is(err, ErrNotFound) {
		return Secret{}, err
	}
	t := now()
	if _, err := d.ExecContext(ctx,
		`INSERT INTO secrets (name, ciphertext, nonce, upstream_base, inject_kind, inject_name, inject_template, rate_per_min, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		s.Name, s.Ciphertext, s.Nonce, s.UpstreamBase, s.InjectKind, s.InjectName, s.InjectTemplate, s.RatePerMin, t, t); err != nil {
		return Secret{}, err
	}
	return d.GetSecretByName(ctx, s.Name)
}

// UpdateSecret changes the settings of s.Name; the value is replaced only when
// s.Ciphertext is non-empty.
func (d *DB) UpdateSecret(ctx context.Context, s Secret) (Secret, error) {
	q := `UPDATE secrets SET upstream_base = ?, inject_kind = ?, inject_name = ?, inject_template = ?, rate_per_min = ?, updated_at = ?`
	args := []any{s.UpstreamBase, s.InjectKind, s.InjectName, s.InjectTemplate, s.RatePerMin, now()}
	if len(s.Ciphertext) > 0 {
		q += `, ciphertext = ?, nonce = ?`
		args = append(args, s.Ciphertext, s.Nonce)
	}
	args = append(args, s.Name)
	res, err := d.ExecContext(ctx, q+` WHERE name = ?`, args...)
	if err != nil {
		return Secret{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return Secret{}, ErrNotFound
	}
	return d.GetSecretByName(ctx, s.Name)
}

// GetSecretByName returns one secret.
func (d *DB) GetSecretByName(ctx context.Context, name string) (Secret, error) {
	s, err := scanSecret(d.QueryRowContext(ctx, `SELECT `+secretCols+` FROM secrets WHERE name = ?`, name))
	return s, notFound(err)
}

// ListSecrets returns all secrets by name.
func (d *DB) ListSecrets(ctx context.Context) ([]Secret, error) {
	rows, err := d.QueryContext(ctx, `SELECT `+secretCols+` FROM secrets ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Secret
	for rows.Next() {
		s, err := scanSecret(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// DeleteSecret removes a secret and its page links.
func (d *DB) DeleteSecret(ctx context.Context, name string) error {
	res, err := d.ExecContext(ctx, `DELETE FROM secrets WHERE name = ?`, name)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// AttachSecret links a secret to a page (idempotent).
func (d *DB) AttachSecret(ctx context.Context, secretID, pageID int64) error {
	_, err := d.ExecContext(ctx, `INSERT OR IGNORE INTO secret_pages (secret_id, page_id) VALUES (?, ?)`, secretID, pageID)
	return err
}

// DetachSecret removes the link (idempotent).
func (d *DB) DetachSecret(ctx context.Context, secretID, pageID int64) error {
	_, err := d.ExecContext(ctx, `DELETE FROM secret_pages WHERE secret_id = ? AND page_id = ?`, secretID, pageID)
	return err
}

// SecretPageSlugs returns the slugs of the pages a secret is attached to.
func (d *DB) SecretPageSlugs(ctx context.Context, secretID int64) ([]string, error) {
	rows, err := d.QueryContext(ctx,
		`SELECT p.slug FROM secret_pages sp JOIN pages p ON p.id = sp.page_id WHERE sp.secret_id = ? ORDER BY p.slug`, secretID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// SecretAttached reports whether the secret is attached to the page.
func (d *DB) SecretAttached(ctx context.Context, secretID, pageID int64) (bool, error) {
	var n int
	err := d.QueryRowContext(ctx, `SELECT COUNT(*) FROM secret_pages WHERE secret_id = ? AND page_id = ?`, secretID, pageID).Scan(&n)
	return n > 0, err
}
