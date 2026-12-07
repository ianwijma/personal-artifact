// Package secrets holds the rules for proxy secrets (spec section 21):
// AES-256-GCM encryption with an HKDF-derived key and input validation.
// The plaintext value only ever leaves this package through Decrypt, which
// only the proxy calls.
package secrets

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/ianwijma/personal-artifact/internal/db"
)

// MaxValueBytes caps a secret value.
const MaxValueBytes = 8 << 10

// Placeholder is replaced by the value in an inject template.
const Placeholder = "{{value}}"

// DeriveKey returns the 32-byte AES key: HKDF-SHA256(PA_SECRET_KEY, "pa-secrets-v1").
func DeriveKey(secretKey []byte) []byte {
	k, err := hkdf.Key(sha256.New, secretKey, nil, "pa-secrets-v1", 32)
	if err != nil {
		panic(err) // 32 bytes from SHA-256 HKDF cannot fail
	}
	return k
}

// Encrypt seals value with AES-256-GCM. The secret name is authenticated, so
// a ciphertext cannot be moved to another secret.
func Encrypt(key []byte, name string, value []byte) (ciphertext, nonce []byte, err error) {
	gcm, err := newGCM(key)
	if err != nil {
		return nil, nil, err
	}
	nonce = make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, nil, err
	}
	return gcm.Seal(nil, nonce, value, []byte(name)), nonce, nil
}

// Decrypt opens a stored value; an error means a wrong key (PA_SECRET_KEY changed) or damaged data.
func Decrypt(key []byte, name string, ciphertext, nonce []byte) ([]byte, error) {
	gcm, err := newGCM(key)
	if err != nil {
		return nil, err
	}
	if len(nonce) != gcm.NonceSize() {
		return nil, errors.New("secrets: bad nonce")
	}
	return gcm.Open(nil, nonce, ciphertext, []byte(name))
}

func newGCM(key []byte) (cipher.AEAD, error) {
	b, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(b)
}

// --- validation ---

var (
	nameRe   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)
	headerRe = regexp.MustCompile(`^[A-Za-z0-9-]{1,64}$`)
	queryRe  = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}$`)

	// A header the proxy sets itself or that would break the request.
	forbiddenHeaders = map[string]bool{"host": true, "content-length": true, "transfer-encoding": true,
		"connection": true, "upgrade": true, "te": true, "trailer": true, "expect": true}
)

// Input is the writable part of a secret. Value nil = keep the stored value.
type Input struct {
	Name           string
	Value          *string
	UpstreamBase   string
	InjectKind     string
	InjectName     string
	InjectTemplate string
	RatePerMin     int // 0 = 60
}

// Error is a validation failure (HTTP 422).
type Error struct{ Code, Msg string }

func bad(code, msg string) *Error { return &Error{code, msg} }

// ValidName reports whether name is usable in /_pa/proxy/<id>/<name>/.
func ValidName(name string) bool { return nameRe.MatchString(name) }

// Validate checks and normalises in (defaults filled in). needValue = create.
func Validate(in Input, needValue bool) (Input, *Error) {
	if !ValidName(in.Name) {
		return in, bad("invalid_name", "name must match [A-Za-z0-9][A-Za-z0-9_-]{0,63}")
	}
	if in.Value == nil {
		if needValue {
			return in, bad("invalid_value", "value is required")
		}
	} else if *in.Value == "" || len(*in.Value) > MaxValueBytes || strings.ContainsAny(*in.Value, "\r\n\x00") {
		return in, bad("invalid_value", "value must be 1 to 8192 bytes without line breaks")
	}
	u, err := url.Parse(in.UpstreamBase)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return in, bad("invalid_upstream", "upstream_base must be an https URL without credentials, query or fragment")
	}
	switch in.InjectKind {
	case "header":
		if !headerRe.MatchString(in.InjectName) || forbiddenHeaders[strings.ToLower(in.InjectName)] {
			return in, bad("invalid_inject", "inject_name is not a usable header name")
		}
		if in.InjectTemplate == "" {
			in.InjectTemplate = Placeholder
		}
		if !strings.Contains(in.InjectTemplate, Placeholder) || strings.ContainsAny(in.InjectTemplate, "\r\n\x00") {
			return in, bad("invalid_inject", "inject_template must contain {{value}} and no line breaks")
		}
	case "query":
		if !queryRe.MatchString(in.InjectName) {
			return in, bad("invalid_inject", "inject_name is not a usable query parameter name")
		}
		in.InjectTemplate = Placeholder
	default:
		return in, bad("invalid_inject", "inject_kind must be header or query")
	}
	if in.RatePerMin == 0 {
		in.RatePerMin = 60
	}
	if in.RatePerMin < 1 || in.RatePerMin > 6000 {
		return in, bad("invalid_rate", "rate_per_min must be 1 to 6000")
	}
	return in, nil
}

// Out is the JSON shape of a secret: metadata only, never the value.
type Out struct {
	Name           string   `json:"name"`
	UpstreamBase   string   `json:"upstream_base"`
	InjectKind     string   `json:"inject_kind"`
	InjectName     string   `json:"inject_name"`
	InjectTemplate string   `json:"inject_template"`
	RatePerMin     int      `json:"rate_per_min"`
	Pages          []string `json:"pages"`
	CreatedAt      string   `json:"created_at"`
	UpdatedAt      string   `json:"updated_at"`
}

// ToOut converts a row (pages may be nil).
func ToOut(s db.Secret, pages []string) Out {
	if pages == nil {
		pages = []string{}
	}
	f := func(v int64) string { return time.Unix(v, 0).UTC().Format(time.RFC3339) }
	return Out{Name: s.Name, UpstreamBase: s.UpstreamBase, InjectKind: s.InjectKind, InjectName: s.InjectName,
		InjectTemplate: s.InjectTemplate, RatePerMin: s.RatePerMin, Pages: pages,
		CreatedAt: f(s.CreatedAt), UpdatedAt: f(s.UpdatedAt)}
}
