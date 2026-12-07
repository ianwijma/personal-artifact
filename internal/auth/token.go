package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"math/big"
	"strings"

	"github.com/ianwijma/personal-artifact/internal/db"
)

const (
	tokenPrefix  = "pa_"
	tokenRandLen = 43
	base62       = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
)

// GenerateToken returns a new token `pa_<43 base62>`, its 8-char display
// prefix and its sha256 hex hash (the only part that is stored).
func GenerateToken() (plain, prefix, hash string, err error) {
	var b strings.Builder
	b.WriteString(tokenPrefix)
	max := big.NewInt(int64(len(base62)))
	for i := 0; i < tokenRandLen; i++ {
		n, err := rand.Int(rand.Reader, max)
		if err != nil {
			return "", "", "", err
		}
		b.WriteByte(base62[n.Int64()])
	}
	plain = b.String()
	return plain, plain[:8], HashToken(plain), nil
}

// HashToken returns the sha256 hex of a plaintext token.
func HashToken(plain string) string {
	sum := sha256.Sum256([]byte(plain))
	return hex.EncodeToString(sum[:])
}

// CreateToken generates a token, stores its hash under label and returns the
// plaintext (shown once). Label must be unique.
func CreateToken(ctx context.Context, d *db.DB, label string) (string, error) {
	plain, prefix, hash, err := GenerateToken()
	if err != nil {
		return "", err
	}
	if _, err := d.CreateToken(ctx, label, prefix, hash); err != nil {
		return "", err
	}
	return plain, nil
}

// VerifyToken looks the plaintext token up. It returns db.ErrNotFound for an
// unknown or revoked token. last_used_at is updated at most once per minute.
func VerifyToken(ctx context.Context, d *db.DB, plain string) (db.Token, error) {
	if !strings.HasPrefix(plain, tokenPrefix) {
		return db.Token{}, db.ErrNotFound
	}
	t, err := d.GetTokenByHash(ctx, HashToken(plain))
	if err != nil {
		return db.Token{}, err
	}
	if t.RevokedAt != nil {
		return db.Token{}, db.ErrNotFound
	}
	if nowUnix := timeNow().Unix(); t.LastUsedAt == nil || nowUnix-*t.LastUsedAt >= 60 {
		_ = d.TouchToken(ctx, t.ID)
	}
	return t, nil
}
