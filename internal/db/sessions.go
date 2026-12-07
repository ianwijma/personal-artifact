package db

import "context"

// Session is an owner gallery session. IDHash is the sha256 of the cookie value.
type Session struct {
	IDHash     string
	CreatedAt  int64
	ExpiresAt  int64
	LastSeenAt int64
	UserAgent  string
}

// CreateSession inserts a session expiring at expiresAt (unix seconds).
func (d *DB) CreateSession(ctx context.Context, idHash string, expiresAt int64, userAgent string) error {
	t := now()
	_, err := d.ExecContext(ctx,
		`INSERT INTO sessions (id_hash, created_at, expires_at, last_seen_at, user_agent) VALUES (?, ?, ?, ?, ?)`,
		idHash, t, expiresAt, t, userAgent)
	return err
}

// GetSession returns the session, expired or not; callers compare ExpiresAt.
func (d *DB) GetSession(ctx context.Context, idHash string) (Session, error) {
	var s Session
	err := d.QueryRowContext(ctx,
		`SELECT id_hash, created_at, expires_at, last_seen_at, user_agent FROM sessions WHERE id_hash = ?`, idHash).
		Scan(&s.IDHash, &s.CreatedAt, &s.ExpiresAt, &s.LastSeenAt, &s.UserAgent)
	return s, notFound(err)
}

// TouchSession sets last_seen_at.
func (d *DB) TouchSession(ctx context.Context, idHash string) error {
	_, err := d.ExecContext(ctx, `UPDATE sessions SET last_seen_at = ? WHERE id_hash = ?`, now(), idHash)
	return err
}

// DeleteSession removes one session (logout).
func (d *DB) DeleteSession(ctx context.Context, idHash string) error {
	_, err := d.ExecContext(ctx, `DELETE FROM sessions WHERE id_hash = ?`, idHash)
	return err
}

// DeleteExpiredSessions removes sessions with expires_at <= nowUnix and returns the count.
func (d *DB) DeleteExpiredSessions(ctx context.Context, nowUnix int64) (int64, error) {
	res, err := d.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at <= ?`, nowUnix)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
