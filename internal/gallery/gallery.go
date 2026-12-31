// Package gallery serves the owner gallery: login, page list, details, trash
// and tokens. Pages are server-rendered; actions are small fetch calls to
// /api/v1 with the session cookie (see static/app.js).
package gallery

import (
	"bytes"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/ianwijma/personal-artifact/internal/asset"
	"github.com/ianwijma/personal-artifact/internal/auth"
)

//go:embed templates/*.html static/*
var assets embed.FS

// staticFiles are the files of static/ and their content types.
var staticFiles = map[string]string{
	"style.css":     "text/css; charset=utf-8",
	"app.js":        "text/javascript; charset=utf-8",
	"icon.svg":      "image/svg+xml",
	"touchicon.png": "image/png", // iOS home screen: it takes no SVG
}

// staticURLs maps a file of static/ to its URL, which carries a hash of the
// file's content (D40): "style.css" is served at /static/style-<hash>.css.
// staticMux serves exactly those URLs.
var staticURLs, staticMux = buildStatic()

func buildStatic() (map[string]string, *http.ServeMux) {
	urls, mux := map[string]string{}, http.NewServeMux()
	for name, contentType := range staticFiles {
		data, err := assets.ReadFile("static/" + name)
		if err != nil {
			panic(err)
		}
		urls[name] = "/static/" + asset.Name(name, data)
		mux.Handle(urls[name], asset.Handler(contentType, data))
	}
	mux.HandleFunc("/static/", asset.NotFound)
	return urls, mux
}

// staticURL is the template function `static`. An unknown name stops the
// render, so a typo in a template fails the tests instead of a page.
func staticURL(name string) (string, error) {
	u, ok := staticURLs[name]
	if !ok {
		return "", fmt.Errorf("no static file %q", name)
	}
	return u, nil
}

// Deps are the gallery's dependencies.
type Deps struct {
	Auth   *auth.Auth
	API    http.Handler // the /api/v1 handler; reads go through it in-process
	Logger *slog.Logger
	// Version is the running build ("0.2.0", or "dev"); shown in the sidebar.
	Version string
}

// releaseVersion matches a released build: 0.2.0 or 0.2.0-rc.1.
var releaseVersion = regexp.MustCompile(`^\d+\.\d+\.\d+(-[0-9A-Za-z.]+)?$`)

// build is what the sidebar shows: the version, and for a released build the
// link to its GitHub release.
type build struct{ Label, URL string }

func buildInfo(version string) build {
	if version == "" {
		version = "dev"
	}
	if !releaseVersion.MatchString(version) {
		return build{Label: version}
	}
	return build{Label: "v" + version, URL: "https://github.com/ianwijma/personal-artifact/releases/tag/v" + version}
}

// Gallery renders the HTML routes.
type Gallery struct {
	d    Deps
	tmpl *template.Template
}

// New parses the embedded templates.
func New(d Deps) *Gallery {
	if d.Logger == nil {
		d.Logger = slog.Default()
	}
	info := buildInfo(d.Version)
	funcs := template.FuncMap{
		"build": func() build { return info },
		"join":  strings.Join,
		"short": func(s string) string {
			if len(s) >= 16 {
				return strings.Replace(s[:16], "T", " ", 1)
			}
			return s
		},
		"rollback": func(n int64) string { return fmt.Sprintf(`{"to":%d}`, n) },
		"modes":    func() []string { return []string{"private", "link", "password", "public"} },
		"path":     url.PathEscape,
		"static":   staticURL,
		"previous": func(n int64) int64 { return max(n-1, 1) },
		"size":     humanSize,
		"has": func(list []string, s string) bool {
			for _, x := range list {
				if x == s {
					return true
				}
			}
			return false
		},
		"deref": func(s *string) string {
			if s == nil {
				return ""
			}
			return *s
		},
	}
	t := template.Must(template.New("").Funcs(funcs).ParseFS(assets, "templates/*.html"))
	return &Gallery{d: d, tmpl: t}
}

// humanSize prints a byte count as B, KB or MB.
func humanSize(n int64) string {
	switch {
	case n < 1024:
		return fmt.Sprintf("%d B", n)
	case n < 1<<20:
		return fmt.Sprintf("%.1f KB", float64(n)/1024)
	}
	return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
}

// Handler serves everything the gallery owns except login/logout (mounted by
// the server on their own slots): `/`, details, trash, tokens, `/static/`.
func (g *Gallery) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/static/", staticMux)
	mux.HandleFunc("GET /{$}", g.guard(g.list))
	mux.HandleFunc("GET /details/{slug}", g.guard(g.details))
	mux.HandleFunc("GET /review/{slug}", g.guard(g.review))
	mux.HandleFunc("GET /compare/{slug}", g.guard(g.compare))
	mux.HandleFunc("GET /trash", g.guard(g.trash))
	mux.HandleFunc("GET /tokens", g.guard(g.tokens))
	mux.HandleFunc("GET /secrets", g.guard(g.secrets))
	mux.HandleFunc("GET /audit", g.guard(g.audit))
	return mux
}

// LoginPage handles GET /login.
func (g *Gallery) LoginPage() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next := auth.SafeNext(r.URL.Query().Get("next"))
		if g.d.Auth.OwnerSession(w, r) {
			http.Redirect(w, r, next, http.StatusSeeOther)
			return
		}
		g.render(w, http.StatusOK, "login", map[string]any{"Next": next})
	})
}

// Logout handles POST /logout: ends the session, then goes to the login page.
func (g *Gallery) Logout() http.Handler {
	inner := g.d.Auth.LogoutHandler()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !g.d.Auth.OriginOK(r) {
			http.Error(w, "bad Origin", http.StatusForbidden)
			return
		}
		bw := newBuf()
		inner.ServeHTTP(bw, r)
		for _, c := range bw.h.Values("Set-Cookie") {
			w.Header().Add("Set-Cookie", c)
		}
		http.Redirect(w, r, "/login", http.StatusSeeOther)
	})
}

// guard requires the owner session, else redirects to the login page.
func (g *Gallery) guard(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !g.d.Auth.OwnerSession(w, r) {
			http.Redirect(w, r, "/login?next="+url.QueryEscape(r.URL.RequestURI()), http.StatusFound)
			return
		}
		h(w, r)
	}
}

func (g *Gallery) render(w http.ResponseWriter, status int, name string, data any) {
	var b bytes.Buffer
	if err := g.tmpl.ExecuteTemplate(&b, name, data); err != nil {
		g.d.Logger.Error("gallery render", "tmpl", name, "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = w.Write(b.Bytes())
}

var errNotFound = errors.New("not found")

// api runs an in-process GET against /api/v1 as the owner (same cookie) and
// decodes the JSON answer, so the gallery reuses the API's output shapes.
func (g *Gallery) api(r *http.Request, path string, out any) error {
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Cookie", r.Header.Get("Cookie"))
	req.RemoteAddr = r.RemoteAddr
	bw := newBuf()
	g.d.API.ServeHTTP(bw, req)
	switch bw.status {
	case http.StatusOK:
		return json.Unmarshal(bw.body.Bytes(), out)
	case http.StatusNotFound:
		return errNotFound
	}
	return fmt.Errorf("api %s: status %d", path, bw.status)
}

func (g *Gallery) fail(w http.ResponseWriter, err error) {
	if errors.Is(err, errNotFound) {
		http.Error(w, "404 page not found", http.StatusNotFound)
		return
	}
	g.d.Logger.Error("gallery", "err", err)
	http.Error(w, "internal error", http.StatusInternalServerError)
}

// buf is a minimal in-memory ResponseWriter.
type buf struct {
	h      http.Header
	status int
	body   bytes.Buffer
}

func newBuf() *buf { return &buf{h: http.Header{}, status: http.StatusOK} }

func (b *buf) Header() http.Header         { return b.h }
func (b *buf) WriteHeader(c int)           { b.status = c }
func (b *buf) Write(p []byte) (int, error) { return b.body.Write(p) }
