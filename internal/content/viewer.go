package content

import (
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"time"

	"github.com/ianwijma/personal-artifact/internal/auth"
	"github.com/ianwijma/personal-artifact/internal/db"
)

// viewablePage returns the page when it exists and is neither trashed nor expired.
func (s *Server) viewablePage(r *http.Request, slug string) (db.Page, bool, error) {
	if !slugRe.MatchString(slug) {
		return db.Page{}, false, nil
	}
	p, err := s.deps.DB.GetPageBySlug(r.Context(), slug)
	if errors.Is(err, db.ErrNotFound) {
		return db.Page{}, false, nil
	}
	if err != nil {
		return db.Page{}, false, err
	}
	if p.TrashedAt != nil || (p.ExpiresAt != nil && *p.ExpiresAt <= s.deps.Now().Unix()) {
		return db.Page{}, false, nil
	}
	return p, true, nil
}

func (s *Server) setGrant(w http.ResponseWriter, p db.Page, kind string) {
	ttl := s.deps.Config.ViewerTTL
	exp := s.deps.Now().Add(ttl)
	http.SetCookie(w, &http.Cookie{
		Name:     auth.GrantCookieName(p.Slug, s.deps.Auth.Dev),
		Value:    auth.SignGrant(s.deps.Config.SecretKey, auth.PageKey(p.Slug, p.ID, p.CreatedAt), kind, p.ShareEpoch, exp.Unix()),
		Path:     "/",
		MaxAge:   int(ttl / time.Second),
		HttpOnly: true,
		Secure:   !s.deps.Auth.Dev,
		SameSite: http.SameSiteLaxMode,
	})
}

// secretLink handles GET /_pa/s/<id>/<secret>: a valid secret sets the grant
// and redirects to the page; anything else answers like a private page.
func (s *Server) secretLink(w http.ResponseWriter, r *http.Request) {
	setHelperHeaders(w.Header())
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	slug := r.PathValue("id")
	p, ok, err := s.viewablePage(r, slug)
	if err != nil {
		s.fail(w, "secret link", err)
		return
	}
	if !ok || p.ShareMode != db.ShareLink ||
		!auth.CheckLinkSecret(s.deps.Config.SecretKey, auth.PageKey(p.Slug, p.ID, p.CreatedAt), p.ShareEpoch, r.PathValue("secret")) {
		redirect(w, r, loginURL(slug), http.StatusFound)
		return
	}
	if linkExpired(p, s.deps.Now()) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusGone)
		_, _ = io.WriteString(w, "<!doctype html><meta charset=\"utf-8\"><title>Link expired</title><p>This link expired.</p>")
		return
	}
	s.setGrant(w, p, auth.GrantLink)
	dest := "/page/" + p.Slug
	if r.URL.Query().Get("_pa") == "print" {
		dest = "/embed/" + p.Slug + "/?_pa=print"
	}
	w.Header().Set("Location", dest) // only _pa=print is carried, never the rest of the query
	w.WriteHeader(http.StatusFound)
}

// passwordLogin handles GET (form) and POST (check) on /_pa/login/<id>.
func (s *Server) passwordLogin(w http.ResponseWriter, r *http.Request) {
	setHelperHeaders(w.Header())
	slug := r.PathValue("id")
	p, ok, err := s.viewablePage(r, slug)
	if err != nil {
		s.fail(w, "password login", err)
		return
	}
	if !ok || p.ShareMode != db.SharePassword {
		redirect(w, r, loginURL(slug), http.StatusFound)
		return
	}
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		loginForm(w, p.Slug, "", http.StatusOK)
	case http.MethodPost:
		key := auth.ClientIP(r, s.deps.Config.TrustedProxies) + "|" + p.Slug
		if s.loginLimiter.Blocked(key) {
			http.Error(w, "too many failed attempts", http.StatusTooManyRequests)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 1<<16)
		if err := r.ParseForm(); err != nil {
			http.Error(w, "bad form", http.StatusBadRequest)
			return
		}
		good, err := auth.VerifyPassword(r.PostForm.Get("password"), p.PasswordHash)
		if err != nil || !good {
			s.loginLimiter.Fail(key)
			loginForm(w, p.Slug, "Wrong password.", http.StatusUnauthorized)
			return
		}
		s.loginLimiter.Reset(key)
		s.setGrant(w, p, auth.GrantPassword)
		redirect(w, r, "/page/"+p.Slug, http.StatusFound)
	default:
		w.Header().Set("Allow", "GET, HEAD, POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func loginForm(w http.ResponseWriter, slug, msg string, status int) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	if msg != "" {
		msg = "<p>" + html.EscapeString(msg) + "</p>"
	}
	_, _ = io.WriteString(w, fmt.Sprintf(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>Password required</title></head>
<body><form method="post" action="/_pa/login/%s"><p>This page is password protected.</p>%s<input type="password" name="password" autofocus required> <button type="submit">Open</button></form></body></html>
`, slug, msg))
}
