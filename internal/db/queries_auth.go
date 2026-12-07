package db

import "context"

// ExtendSession sets a session's expires_at and last_seen_at (sliding expiry).
func (d *DB) ExtendSession(ctx context.Context, idHash string, expiresAt int64) error {
	_, err := d.ExecContext(ctx,
		`UPDATE sessions SET expires_at = ?, last_seen_at = ? WHERE id_hash = ?`, expiresAt, now(), idHash)
	return err
}
