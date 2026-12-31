package content

import (
	"encoding/json"
	"html/template"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/ianwijma/personal-artifact/internal/asset"
	"github.com/ianwijma/personal-artifact/internal/auth"
	"github.com/ianwijma/personal-artifact/internal/blob"
	"github.com/ianwijma/personal-artifact/internal/config"
	"github.com/ianwijma/personal-artifact/internal/datastore"
	"github.com/ianwijma/personal-artifact/internal/db"
	"github.com/ianwijma/personal-artifact/internal/diff"
	"github.com/ianwijma/personal-artifact/internal/filestore"
	"github.com/ianwijma/personal-artifact/internal/markdown"
	"github.com/ianwijma/personal-artifact/internal/proxy"
	"github.com/ianwijma/personal-artifact/internal/runtime"
	"github.com/ianwijma/personal-artifact/internal/secrets"
)

// Deps are the content server's dependencies. Later tasks add fields.
type Deps struct {
	Config config.Config
	DB     *db.DB
	Blob   blob.Store
	Logger *slog.Logger
	Now    func() time.Time
	Auth   *auth.Auth

	// Diff is the compare engine shared with the API (nil = own engine).
	Diff *diff.Engine

	// Stats counts page views (nil = off). *stats.Counter implements it.
	Stats ViewCounter

	// Broker feeds /_pa/live (nil = live update off).
	Broker *runtime.Broker

	// BlobMu is shared with the sweeper and the API (nil = own lock): a stored
	// file write holds RLock, blob GC holds Lock.
	BlobMu *sync.RWMutex
}

// ViewCounter counts one view of a page (M4).
type ViewCounter interface {
	Hit(pageID int64, ip, userAgent string, at time.Time)
}

// Server serves /embed/, /page/, /full/ and /_pa/.
type Server struct {
	deps Deps
	mux  *http.ServeMux

	diff      *diff.Engine
	signer    runtime.Signer
	heartbeat time.Duration // SSE keep-alive; 0 = default

	shell *template.Template // /page/ and /full/ shell

	sandboxCSP string // empty = header not sent
	sourcesCSP string // empty = header not sent

	loginLimiter   *auth.Limiter // password form: 10 failures per IP per page per 15 min
	commentLimiter *auth.Limiter // viewer comments: 10 posts per IP per page per hour

	viewedMu sync.Mutex
	viewed   map[int64]time.Time // last_viewed_at throttle, per page id
}

// New builds the content server. The page CSP is built once, here.
func New(d Deps) *Server {
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.Logger == nil {
		d.Logger = slog.Default()
	}
	s := &Server{
		deps:           d,
		loginLimiter:   auth.NewLimiter(10, 15*time.Minute),
		commentLimiter: auth.NewLimiter(10, time.Hour),
		viewed:         map[int64]time.Time{},
		signer:         runtime.Signer{Key: d.Config.SecretKey, TTL: d.Config.PageTokenTTL},
	}
	s.sandboxCSP, s.sourcesCSP = PageCSP(d.Config)
	s.diff = d.Diff
	if s.diff == nil {
		s.diff = &diff.Engine{DB: d.DB, Blob: d.Blob, MaxBytes: d.Config.DiffMaxKB * 1024}
	}

	s.mux = http.NewServeMux()
	s.mux.Handle(markdown.AssetPrefix, markdown.Handler())
	s.mux.Handle(runtime.AssetPath, runtime.AssetHandler())
	s.mux.Handle(runtime.PrintJSPath, asset.Handler("text/javascript; charset=utf-8", runtime.PrintJS()))
	s.mux.Handle(runtime.PrintCSSPath, asset.Handler("text/css; charset=utf-8", runtime.PrintCSS()))
	s.mux.Handle(diff.JSPath, asset.Handler("text/javascript; charset=utf-8", diff.JS()))
	s.mux.Handle(diff.CSSPath, asset.Handler("text/css; charset=utf-8", diff.CSS()))
	s.mux.HandleFunc("/_pa/live/{id}", s.live)
	s.mux.HandleFunc("/_pa/comments/{id}", s.viewerComments)
	ds := &datastore.Server{
		DB:      d.DB,
		Limits:  datastore.Limits{MaxValueBytes: d.Config.DataMaxValKB * 1024, MaxPageBytes: d.Config.DataMaxKBPage * 1024},
		Verify:  s.verifyPage,
		Limiter: auth.NewLimiter(60, time.Minute),
		Client:  func(r *http.Request) string { return auth.ClientIP(r, d.Config.TrustedProxies) },
		Logger:  d.Logger,
	}
	s.mux.HandleFunc("/_pa/data/{id}", ds.Handle)
	s.mux.HandleFunc("/_pa/data/{id}/{key}", ds.Handle)
	if d.BlobMu == nil {
		d.BlobMu = &sync.RWMutex{}
	}
	fsrv := &filestore.Server{
		Store:   &filestore.Store{Config: d.Config, DB: d.DB, Blob: d.Blob, BlobMu: d.BlobMu},
		Verify:  s.verifyPage,
		Limiter: auth.NewLimiter(60, time.Minute),
		Client:  func(r *http.Request) string { return auth.ClientIP(r, d.Config.TrustedProxies) },
		Logger:  d.Logger,
	}
	s.mux.HandleFunc("/_pa/files/{id}/{name}", fsrv.Handle)
	s.mux.HandleFunc("/_pa/app/{id}", s.appPermissions)
	px := proxy.New(proxy.Options{
		DB: d.DB, Key: secrets.DeriveKey(d.Config.SecretKey), Verify: s.verifyPage,
		Timeout: d.Config.ProxyTimeout, MaxBytes: int64(d.Config.ProxyMaxMB) << 20,
		AllowPrivate: d.Config.ProxyAllowPriv, Logger: d.Logger, Now: d.Now,
	})
	s.mux.Handle("/_pa/proxy/{id}/{name}", px)
	s.mux.Handle("/_pa/proxy/{id}/{name}/{rest...}", px)
	s.mux.HandleFunc("/_pa/s/{id}/{secret}", s.secretLink)
	s.mux.HandleFunc("/_pa/login/{id}", s.passwordLogin)
	s.mux.Handle(ShellJSPath, asset.Handler("text/javascript; charset=utf-8", shellAsset("shell.js")))
	s.mux.Handle(ShellCSSPath, asset.Handler("text/css; charset=utf-8", shellAsset("shell.css")))
	s.mux.Handle(ShellIconPath, asset.Handler("image/svg+xml", shellAsset("icon.svg")))
	s.mux.Handle(ShellTouchIconPath, asset.Handler("image/png", shellAsset("touchicon.png")))
	s.shell = parseShellTemplate()
	s.mux.HandleFunc("/embed/", s.servePage)
	s.mux.HandleFunc("/page/", s.serveShell)
	s.mux.HandleFunc("/full/", s.serveShell)
	return s
}

// verifyPage checks the page token of a runtime request against the page id
// in the path (M7 endpoints).
func (s *Server) verifyPage(r *http.Request) (runtime.Claims, db.Page, bool) {
	c, p, err := s.signer.Verify(r.Context(), s.deps.DB, runtime.FromRequest(r, false), s.deps.Now())
	if err != nil || p.Slug != r.PathValue("id") {
		return runtime.Claims{}, db.Page{}, false
	}
	return c, p, true
}

// appPermissions handles GET /_pa/app/<id>: is this a valid page token of the
// page, and which server features are on (D47). The app shell asks it with the
// page token a frame sent along with an app call, so the shell only acts for a
// document that really is this page (a frame can navigate away to another site).
func (s *Server) appPermissions(w http.ResponseWriter, r *http.Request) {
	if runtime.Preflight(w, r) {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET, OPTIONS")
		auth.WriteError(w, http.StatusMethodNotAllowed, "invalid_method", "GET only")
		return
	}
	_, p, ok := s.verifyPage(r)
	if !ok {
		auth.WriteError(w, http.StatusUnauthorized, "unauthorized", "invalid page token")
		return
	}
	allow := strings.Fields(p.Allow)
	if allow == nil {
		allow = []string{}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"allow": allow})
}

// Handler returns the handler for every /page/ and /_pa/ path (no prefix stripping).
func (s *Server) Handler() http.Handler { return s.mux }

const (
	sandboxPolicy = "sandbox allow-scripts allow-forms allow-popups allow-popups-to-escape-sandbox allow-modals allow-downloads"

	scriptCDNs = "https://cdnjs.cloudflare.com https://cdn.jsdelivr.net https://unpkg.com https://cdn.tailwindcss.com https://code.jquery.com"
)

// PageCSP builds the two Content-Security-Policy values of /page/ responses
// (spec section 8). An empty result means that header is not sent.
func PageCSP(c config.Config) (sandbox, sources string) {
	if c.PageSandbox {
		sandbox = sandboxPolicy
	}
	if c.PageSources == "open" {
		return sandbox, ""
	}
	extra := ""
	if len(c.PageSourcesExtra) > 0 {
		extra = " " + strings.Join(c.PageSourcesExtra, " ")
	}
	sources = strings.Join([]string{
		"default-src 'self' data: blob:",
		"script-src 'self' 'unsafe-inline' 'unsafe-eval' " + scriptCDNs + extra,
		"style-src 'self' 'unsafe-inline' https://fonts.googleapis.com" + extra,
		"font-src 'self' data: https://fonts.gstatic.com" + extra,
		"img-src 'self' data: blob: https:",
		"media-src 'self' data: blob: https:",
		"connect-src 'self' data: blob: https: wss:",
		"frame-ancestors 'self'",
		"base-uri 'self'",
		"form-action 'self'",
	}, "; ")
	return sandbox, sources
}

// setPageHeaders sets the headers every /page/ response carries.
func (s *Server) setPageHeaders(h http.Header) {
	if s.sandboxCSP != "" {
		h.Add("Content-Security-Policy", s.sandboxCSP)
	}
	if s.sourcesCSP != "" {
		h.Add("Content-Security-Policy", s.sourcesCSP)
	}
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), usb=(), payment=()")
	h.Set("X-Robots-Tag", "noindex, nofollow")
	h.Set("Cache-Control", "private, no-cache")
}

// setHelperHeaders sets the headers of /_pa/ HTML helper responses.
func setHelperHeaders(h http.Header) {
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'self'; form-action 'self'; frame-ancestors 'none'")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cache-Control", "no-store")
}
