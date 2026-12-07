// Package runtime is the page runtime (spec sections 15-16): script-tag
// injection into served HTML, HMAC page tokens, CORS for the /_pa/ runtime
// endpoints, the embedded runtime JS and the live-update broker.
package runtime

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"html"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/ianwijma/personal-artifact/internal/db"
)

// Version names the embedded runtime file; bump it when runtime.js changes.
const Version = "12"

// AssetPath is where the runtime JS is served.
const AssetPath = "/_pa/assets/runtime-" + Version + ".js"

// Print view assets (M6); bump PrintVersion when print.js or print.css change.
const (
	PrintVersion = "1"
	PrintJSPath  = "/_pa/assets/print-" + PrintVersion + ".js"
	PrintCSSPath = "/_pa/assets/print-" + PrintVersion + ".css"
)

// MaxInjectBytes: HTML above this size is served without injection.
const MaxInjectBytes = 10 << 20

//go:embed runtime.js
var runtimeJS []byte

//go:embed print.js
var printJS []byte

//go:embed print.css
var printCSS []byte

// JS returns the embedded runtime script.
func JS() []byte { return runtimeJS }

// PrintJS and PrintCSS return the embedded print view assets.
func PrintJS() []byte  { return printJS }
func PrintCSS() []byte { return printCSS }

// AssetHandler serves the runtime JS (long-cached; the file name is versioned).
func AssetHandler() http.Handler { return StaticHandler("text/javascript; charset=utf-8", runtimeJS) }

// StaticHandler serves one embedded, versioned asset with a long cache.
func StaticHandler(contentType string, data []byte) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		h := w.Header()
		h.Set("Content-Type", contentType)
		h.Set("Cache-Control", "public, max-age=31536000, immutable")
		h.Set("X-Content-Type-Options", "nosniff")
		_, _ = w.Write(data)
	})
}

// PrintTag is the stylesheet and script of the print view.
func PrintTag() string {
	return `<link rel="stylesheet" href="` + PrintCSSPath + `"><script src="` + PrintJSPath + `"></script>`
}

// --- injection ---

var (
	headRe    = regexp.MustCompile(`(?i)<head(?:\s[^>]*)?>`)
	htmlRe    = regexp.MustCompile(`(?i)<html(?:\s[^>]*)?>`)
	doctypeRe = regexp.MustCompile(`(?i)^\s*<!doctype[^>]*>`)
)

// TagParams are the values of the injected script tag.
type TagParams struct {
	Slug    string
	Version int64
	Current bool
	Token   string
	Origin  string
	// Comments is true when the page's viewer_comments setting is on.
	Comments bool
}

// Tag builds the one script tag (spec section 15).
func Tag(p TagParams) string {
	return `<script src="` + AssetPath + `" data-pa-page="` + html.EscapeString(p.Slug) +
		`" data-pa-version="` + strconv.FormatInt(p.Version, 10) +
		`" data-pa-current="` + strconv.FormatBool(p.Current) +
		`" data-pa-token="` + html.EscapeString(p.Token) +
		`" data-pa-origin="` + html.EscapeString(p.Origin) +
		`" data-pa-comments="` + strconv.FormatBool(p.Comments) + `"></script>`
}

// Inject puts tag right after the opening <head> tag, else after <html>, else
// after the doctype, else prepends it.
// Bodies above MaxInjectBytes are returned unchanged.
func Inject(body []byte, tag string) []byte {
	if len(body) > MaxInjectBytes {
		return body
	}
	at := 0
	if loc := headRe.FindIndex(body); loc != nil {
		at = loc[1]
	} else if loc := htmlRe.FindIndex(body); loc != nil {
		at = loc[1]
	} else if loc := doctypeRe.FindIndex(body); loc != nil {
		at = loc[1]
	}
	out := make([]byte, 0, len(body)+len(tag))
	out = append(out, body[:at]...)
	out = append(out, tag...)
	return append(out, body[at:]...)
}

// IsHTML reports whether a stored content type is text/html.
func IsHTML(contentType string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(contentType)), "text/html")
}

// --- page token ---

// Viewer kinds carried by a page token. Owner is set only for visits made with
// the owner session (M7 relies on this).
const (
	KindOwner    = "owner"
	KindLink     = "link"
	KindPassword = "password"
	KindPublic   = "public"
)

// Claims are the signed fields of a page token.
type Claims struct {
	PageID  int64  `json:"p"`
	Created int64  `json:"c"` // page created_at: ids are reused after a purge
	Version int64  `json:"v"`
	Epoch   int64  `json:"e"`
	Kind    string `json:"k"`
	Exp     int64  `json:"x"`
}

// Signer mints and verifies page tokens.
type Signer struct {
	Key []byte
	TTL time.Duration
}

var b64 = base64.RawURLEncoding

func (s Signer) mac(payload string) []byte { return s.macFor("pa-page-token|", payload) }

func (s Signer) macFor(domain, payload string) []byte {
	m := hmac.New(sha256.New, s.Key)
	m.Write([]byte(domain + payload))
	return m.Sum(nil)
}

// --- path token ---

// PathClaims are the signed fields of a path token: the token in
// /embed/~<token>/<id>/... that lets a sandboxed document load its own files.
// It has its own MAC domain, so it never verifies as a page token and a page
// token never verifies as a path token. It authorises reading that page's
// content files and nothing else; Via only says how access was proven so the
// page's current share settings can be re-checked.
type PathClaims struct {
	PageID  int64  `json:"p"`
	Created int64  `json:"c"`
	Epoch   int64  `json:"e"`
	Via     string `json:"a"` // ViaOwner, ViaLink or ViaPassword
	Exp     int64  `json:"x"`
}

// How access to a page was proven (PathClaims.Via).
const (
	ViaOwner    = "owner"
	ViaLink     = "link"
	ViaPassword = "password"
)

const pathDomain = "pa-path-token|"

// MintPath signs path claims for now+TTL. Call it only after the access check passed.
func (s Signer) MintPath(c PathClaims, now time.Time) string {
	c.Exp = now.Add(s.TTL).Unix()
	raw, _ := json.Marshal(c)
	p := b64.EncodeToString(raw)
	return p + "." + b64.EncodeToString(s.macFor(pathDomain, p))
}

// VerifyPath checks a path token's signature and expiry, then the page: same
// created_at and share_epoch, not trashed or expired, and the page's current
// share mode must still allow the way in (owner always; link needs link mode
// and an unexpired share link; password needs password mode).
func (s Signer) VerifyPath(ctx context.Context, pages PageGetter, token string, now time.Time) (PathClaims, db.Page, error) {
	p, sig, ok := strings.Cut(token, ".")
	if !ok {
		return PathClaims{}, db.Page{}, ErrBadToken
	}
	got, err := b64.DecodeString(sig)
	if err != nil || !hmac.Equal(got, s.macFor(pathDomain, p)) {
		return PathClaims{}, db.Page{}, ErrBadToken
	}
	raw, err := b64.DecodeString(p)
	var c PathClaims
	if err != nil || json.Unmarshal(raw, &c) != nil {
		return PathClaims{}, db.Page{}, ErrBadToken
	}
	if c.Exp <= now.Unix() {
		return PathClaims{}, db.Page{}, ErrTokenExpired
	}
	pg, err := pages.GetPageByID(ctx, c.PageID)
	if err != nil {
		return PathClaims{}, db.Page{}, ErrBadToken
	}
	t := now.Unix()
	if pg.ShareEpoch != c.Epoch || pg.CreatedAt != c.Created || pg.TrashedAt != nil ||
		(pg.ExpiresAt != nil && *pg.ExpiresAt <= t) {
		return PathClaims{}, db.Page{}, ErrBadToken
	}
	switch c.Via {
	case ViaOwner:
	case ViaLink:
		if pg.ShareMode != db.ShareLink || (pg.ShareExpiresAt != nil && *pg.ShareExpiresAt <= t) {
			return PathClaims{}, db.Page{}, ErrBadToken
		}
	case ViaPassword:
		if pg.ShareMode != db.SharePassword {
			return PathClaims{}, db.Page{}, ErrBadToken
		}
	default:
		return PathClaims{}, db.Page{}, ErrBadToken
	}
	return c, pg, nil
}

// Mint signs claims for now+TTL. Call it only after the access check passed.
func (s Signer) Mint(c Claims, now time.Time) string {
	c.Exp = now.Add(s.TTL).Unix()
	raw, _ := json.Marshal(c)
	p := b64.EncodeToString(raw)
	return p + "." + b64.EncodeToString(s.mac(p))
}

// Token errors.
var (
	ErrBadToken     = errors.New("runtime: bad token")
	ErrTokenExpired = errors.New("runtime: token expired")
)

// Parse checks the signature and expiry.
func (s Signer) Parse(token string, now time.Time) (Claims, error) {
	p, sig, ok := strings.Cut(token, ".")
	if !ok {
		return Claims{}, ErrBadToken
	}
	got, err := b64.DecodeString(sig)
	if err != nil || !hmac.Equal(got, s.mac(p)) {
		return Claims{}, ErrBadToken
	}
	raw, err := b64.DecodeString(p)
	if err != nil {
		return Claims{}, ErrBadToken
	}
	var c Claims
	if err := json.Unmarshal(raw, &c); err != nil {
		return Claims{}, ErrBadToken
	}
	if c.Exp <= now.Unix() {
		return Claims{}, ErrTokenExpired
	}
	return c, nil
}

// PageGetter is the part of *db.DB that token verification needs.
type PageGetter interface {
	GetPageByID(ctx context.Context, id int64) (db.Page, error)
}

// Verify parses the token and checks it against the page: the epoch must
// match, the page must not be trashed or expired, and a link token dies with
// the share link's expiry.
func (s Signer) Verify(ctx context.Context, pages PageGetter, token string, now time.Time) (Claims, db.Page, error) {
	c, err := s.Parse(token, now)
	if err != nil {
		return Claims{}, db.Page{}, err
	}
	p, err := pages.GetPageByID(ctx, c.PageID)
	if err != nil {
		return Claims{}, db.Page{}, ErrBadToken
	}
	t := now.Unix()
	switch {
	case p.ShareEpoch != c.Epoch,
		p.CreatedAt != c.Created,
		p.TrashedAt != nil,
		p.ExpiresAt != nil && *p.ExpiresAt <= t,
		c.Kind == KindLink && p.ShareExpiresAt != nil && *p.ShareExpiresAt <= t:
		return Claims{}, db.Page{}, ErrBadToken
	}
	return c, p, nil
}

// FromRequest reads the token: `Authorization: PA-Page <token>`, or `?t=`
// when allowQuery (SSE only). Cookies are never looked at.
func FromRequest(r *http.Request, allowQuery bool) string {
	if h := r.Header.Get("Authorization"); strings.HasPrefix(h, "PA-Page ") {
		return strings.TrimSpace(strings.TrimPrefix(h, "PA-Page "))
	}
	if allowQuery {
		return r.URL.Query().Get("t")
	}
	return ""
}

// --- CORS ---

// CORS sets the response headers every runtime endpoint carries.
func CORS(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Access-Control-Allow-Origin", "*")
	h.Add("Vary", "Origin")
}

// Preflight answers an OPTIONS request (204, max-age 600) and reports whether
// it did. Runtime endpoints call it first.
func Preflight(w http.ResponseWriter, r *http.Request) bool {
	CORS(w)
	if r.Method != http.MethodOptions {
		return false
	}
	h := w.Header()
	h.Set("Access-Control-Allow-Methods", "GET, HEAD, POST, PUT, PATCH, DELETE, OPTIONS")
	h.Set("Access-Control-Allow-Headers", "Authorization, Content-Type, If-Match, Accept, Accept-Language, If-None-Match, If-Modified-Since")
	h.Set("Access-Control-Max-Age", "600")
	w.WriteHeader(http.StatusNoContent)
	return true
}
