package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"html"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/ianwijma/personal-artifact/internal/config"
	"github.com/ianwijma/personal-artifact/internal/db"
)

// Identity is who made an authenticated request.
type Identity struct {
	Owner      bool   // owner session
	TokenID    int64  // set for Bearer tokens
	TokenLabel string // set for Bearer tokens
}

type ctxKey struct{}

// IdentityFrom returns the identity set by BearerMiddleware or APIMiddleware.
func IdentityFrom(ctx context.Context) (Identity, bool) {
	id, ok := ctx.Value(ctxKey{}).(Identity)
	return id, ok
}

// Auth bundles what the auth middleware and handlers need.
type Auth struct {
	DB             *db.DB
	PublicURL      string // PA_PUBLIC_URL, compared with Origin
	OwnerPassHash  string // argon2id PHC
	SessionTTL     time.Duration
	Dev            bool // PA_DEV: no Secure flag, no __Host- prefix
	TrustedProxies []*net.IPNet
	// LoginLimiter counts failed logins per client IP (5 per 15 min). Optional.
	LoginLimiter *Limiter
}

// New builds an Auth from the server config.
func New(d *db.DB, c config.Config) *Auth {
	return &Auth{
		DB: d, PublicURL: c.PublicURL, OwnerPassHash: c.OwnerPassHash, SessionTTL: c.SessionTTL,
		Dev: c.Dev, TrustedProxies: c.TrustedProxies,
		LoginLimiter: NewLimiter(5, 15*time.Minute),
	}
}

// SessionCookieName returns the owner session cookie name.
func (a *Auth) SessionCookieName() string {
	if a.Dev {
		return "pa_session"
	}
	return "__Host-pa_session"
}

// WriteError writes the standard `{"error":{"code","message"}}` body.
func WriteError(w http.ResponseWriter, status int, code, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"code": code, "message": msg}})
}

func hashCookie(v string) string {
	sum := sha256.Sum256([]byte(v))
	return hex.EncodeToString(sum[:])
}

func bearer(r *http.Request) (string, bool) {
	h := r.Header.Get("Authorization")
	if len(h) > 7 && strings.EqualFold(h[:7], "bearer ") {
		return strings.TrimSpace(h[7:]), true
	}
	return "", false
}

// BearerMiddleware requires a valid, non-revoked Bearer token (401 otherwise)
// and stores its Identity in the request context.
func (a *Auth) BearerMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, ok := a.bearerIdentity(r)
		if !ok {
			WriteError(w, http.StatusUnauthorized, "unauthorized", "valid bearer token required")
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, id)))
	})
}

func (a *Auth) bearerIdentity(r *http.Request) (Identity, bool) {
	plain, ok := bearer(r)
	if !ok {
		return Identity{}, false
	}
	t, err := VerifyToken(r.Context(), a.DB, plain)
	if err != nil {
		return Identity{}, false
	}
	return Identity{TokenID: t.ID, TokenLabel: t.Label}, true
}

// OwnerFromRequest reports whether the request carries a valid owner session
// cookie. A valid session is touched and its expiry slides forward.
func (a *Auth) OwnerFromRequest(r *http.Request) bool {
	return a.ownerSession(nil, r)
}

// OwnerSession is OwnerFromRequest for gallery requests: it also renews the
// sliding session cookie on w. Never call it on /page/ responses.
func (a *Auth) OwnerSession(w http.ResponseWriter, r *http.Request) bool {
	return a.ownerSession(w, r)
}

// SafeNext returns n when it is a same-site relative path, else "/".
func SafeNext(n string) string { return safeNext(n) }

// ownerSession is OwnerFromRequest; with a non-nil w it also re-sets the
// session cookie when the session slid (at most hourly). Never pass w on
// /page/ responses.
func (a *Auth) ownerSession(w http.ResponseWriter, r *http.Request) bool {
	c, err := r.Cookie(a.SessionCookieName())
	if err != nil || c.Value == "" {
		return false
	}
	h := hashCookie(c.Value)
	s, err := a.DB.GetSession(r.Context(), h)
	if err != nil {
		return false
	}
	now := timeNow()
	if s.ExpiresAt <= now.Unix() {
		return false
	}
	if now.Unix()-s.LastSeenAt >= 60 {
		_ = a.DB.ExtendSession(r.Context(), h, now.Add(a.SessionTTL).Unix())
		if w != nil && s.ExpiresAt-now.Unix() < int64((a.SessionTTL-time.Hour)/time.Second) {
			http.SetCookie(w, a.sessionCookie(c.Value, int(a.SessionTTL.Seconds())))
		}
	}
	return true
}

// APIMiddleware authenticates by Bearer token or owner session cookie. A
// cookie-authenticated request that is not GET/HEAD/OPTIONS must carry an
// Origin equal to PublicURL; `Origin: null` is always rejected (403).
func (a *Auth) APIMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var id Identity
		if _, has := bearer(r); has {
			var ok bool
			if id, ok = a.bearerIdentity(r); !ok {
				WriteError(w, http.StatusUnauthorized, "unauthorized", "invalid bearer token")
				return
			}
		} else if a.ownerSession(w, r) {
			id = Identity{Owner: true}
			switch r.Method {
			case http.MethodGet, http.MethodHead, http.MethodOptions:
			default:
				if !a.originOK(r) {
					WriteError(w, http.StatusForbidden, "forbidden", "bad Origin")
					return
				}
			}
		} else {
			WriteError(w, http.StatusUnauthorized, "unauthorized", "login or bearer token required")
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, id)))
	})
}

// OriginOK reports whether the request's Origin equals PublicURL.
func (a *Auth) OriginOK(r *http.Request) bool { return a.originOK(r) }

func (a *Auth) originOK(r *http.Request) bool {
	o := r.Header.Get("Origin")
	if o == "" || o == "null" {
		return false
	}
	return strings.TrimRight(o, "/") == strings.TrimRight(a.PublicURL, "/")
}

// RequireOwner rejects (403) anything that is not an owner session, e.g. for
// token management. Use after APIMiddleware.
func RequireOwner(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if id, ok := IdentityFrom(r.Context()); !ok || !id.Owner {
			WriteError(w, http.StatusForbidden, "forbidden", "owner session required")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// LoginHandler handles POST /login. The password comes from a form field
// `password` or a JSON body {"password":"..."}. On success it sets the session
// cookie and answers 204 (JSON) or 303 to the safe relative `next` (form).
// Wrong password 401; too many failures per IP 429.
func (a *Auth) LoginHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			WriteError(w, http.StatusMethodNotAllowed, "invalid_method", "POST only")
			return
		}
		ip := ClientIP(r, a.TrustedProxies)
		if a.LoginLimiter != nil && a.LoginLimiter.Blocked(ip) {
			WriteError(w, http.StatusTooManyRequests, "rate_limited", "too many failed logins")
			return
		}
		isJSON := strings.HasPrefix(r.Header.Get("Content-Type"), "application/json")
		var password, next string
		if isJSON {
			var b struct {
				Password string `json:"password"`
			}
			if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&b); err != nil {
				WriteError(w, http.StatusUnprocessableEntity, "invalid_body", "bad JSON")
				return
			}
			password = b.Password
		} else {
			r.Body = http.MaxBytesReader(w, r.Body, 1<<16)
			if err := r.ParseForm(); err != nil {
				WriteError(w, http.StatusUnprocessableEntity, "invalid_body", "bad form")
				return
			}
			password, next = r.PostForm.Get("password"), r.PostForm.Get("next")
		}
		ok, err := VerifyPassword(password, a.OwnerPassHash)
		if err != nil || !ok {
			if a.LoginLimiter != nil {
				a.LoginLimiter.Fail(ip)
			}
			WriteError(w, http.StatusUnauthorized, "unauthorized", "wrong password")
			return
		}
		if a.LoginLimiter != nil {
			a.LoginLimiter.Reset(ip)
		}
		raw := make([]byte, 32)
		if _, err := rand.Read(raw); err != nil {
			WriteError(w, http.StatusInternalServerError, "internal", "random failed")
			return
		}
		val := base64.RawURLEncoding.EncodeToString(raw)
		exp := timeNow().Add(a.SessionTTL)
		if err := a.DB.CreateSession(r.Context(), hashCookie(val), exp.Unix(), r.UserAgent()); err != nil {
			WriteError(w, http.StatusInternalServerError, "internal", "session failed")
			return
		}
		http.SetCookie(w, a.sessionCookie(val, int(a.SessionTTL.Seconds())))
		a.audit(r, "login", ip)
		if isJSON {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		http.Redirect(w, r, safeNext(next), http.StatusSeeOther)
	})
}

// LoginPageHandler handles GET /login: a plain unstyled password form that
// POSTs to /login with a hidden, sanitised `next`.
func (a *Auth) LoginPageHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		next := html.EscapeString(safeNext(r.URL.Query().Get("next")))
		_, _ = w.Write([]byte(`<!doctype html><html><head><meta charset="utf-8"><title>Login</title></head><body>` +
			`<form method="post" action="/login"><input type="hidden" name="next" value="` + next + `">` +
			`<label>Password <input type="password" name="password" autofocus required></label> ` +
			`<button type="submit">Log in</button></form></body></html>`))
	})
}

// LogoutHandler handles POST /logout: deletes the session, clears the cookie,
// answers 204.
func (a *Auth) LogoutHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if c, err := r.Cookie(a.SessionCookieName()); err == nil && c.Value != "" {
			if _, err := a.DB.GetSession(r.Context(), hashCookie(c.Value)); err == nil {
				a.audit(r, "logout", ClientIP(r, a.TrustedProxies))
			}
			_ = a.DB.DeleteSession(r.Context(), hashCookie(c.Value))
		}
		http.SetCookie(w, a.sessionCookie("", -1))
		w.WriteHeader(http.StatusNoContent)
	})
}

// audit records an owner login or logout with the client IP (D52). A failure
// is logged and never fails the request.
func (a *Auth) audit(r *http.Request, action, ip string) {
	b, _ := json.Marshal(map[string]string{"ip": ip})
	err := a.DB.InsertAudit(context.WithoutCancel(r.Context()), db.AuditEntry{
		At: timeNow().Unix(), Actor: db.ActorWeb, Action: action, Details: string(b)})
	if err != nil {
		slog.Error("audit", "action", action, "err", err)
	}
}

func (a *Auth) sessionCookie(val string, maxAge int) *http.Cookie {
	return &http.Cookie{
		Name: a.SessionCookieName(), Value: val, Path: "/", MaxAge: maxAge,
		HttpOnly: true, Secure: !a.Dev, SameSite: http.SameSiteLaxMode,
	}
}

// safeNext allows only same-site relative paths.
func safeNext(n string) string {
	if !strings.HasPrefix(n, "/") || strings.HasPrefix(n, "//") || strings.Contains(n, "\\") {
		return "/"
	}
	for _, r := range n {
		if r < 0x20 || r == 0x7f {
			return "/"
		}
	}
	u, err := url.Parse(n)
	if err != nil || u.Scheme != "" || u.Host != "" {
		return "/"
	}
	return n
}
