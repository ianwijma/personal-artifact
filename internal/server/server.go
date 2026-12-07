package server

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/ianwijma/personal-artifact/internal/blob"
	"github.com/ianwijma/personal-artifact/internal/db"
)

// Deps are the router's dependencies.
type Deps struct {
	DB     *db.DB
	Blob   blob.Store
	Logger *slog.Logger

	API     http.Handler // /api/v1/
	Content http.Handler // /page/, /full/, /embed/ and /_pa/
	Gallery http.Handler // everything else; nil = 404 (M3 adds the gallery)

	// Owner login/logout (auth package). Mounted only when non-nil.
	Login     http.Handler // POST /login
	LoginPage http.Handler // GET /login
	Logout    http.Handler // POST /logout
}

// galleryHeaders are set on every response outside /embed/ and /_pa/ (spec section 8).
var galleryHeaders = map[string]string{
	"Strict-Transport-Security": "max-age=31536000",
	"X-Frame-Options":           "DENY",
	"Content-Security-Policy":   "default-src 'self'; img-src 'self' data:; object-src 'none'; base-uri 'none'; frame-ancestors 'none'",
	"X-Content-Type-Options":    "nosniff",
	"Referrer-Policy":           "same-origin",
}

func galleryHeaderMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		if !strings.HasPrefix(p, "/embed/") && !strings.HasPrefix(p, "/_pa/") {
			h := w.Header()
			for k, v := range galleryHeaders {
				h.Set(k, v)
			}
		}
		next.ServeHTTP(w, r)
	})
}

// New builds the top-level handler (section 2 path table).
func New(d Deps) http.Handler {
	if d.Logger == nil {
		d.Logger = slog.Default()
	}
	mux := http.NewServeMux()

	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte("ok\n"))
	})
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		if err := d.DB.PingContext(ctx); err != nil {
			d.Logger.Warn("readyz: db", "err", err)
			http.Error(w, "db unavailable", http.StatusServiceUnavailable)
			return
		}
		if err := d.Blob.Ping(ctx); err != nil {
			d.Logger.Warn("readyz: storage", "err", err)
			http.Error(w, "storage unavailable", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte("ok\n"))
	})

	if d.API != nil {
		mux.Handle("/api/v1/", d.API)
	}
	if d.Content != nil {
		mux.Handle("/page/", d.Content)
		mux.Handle("/full/", d.Content)
		mux.Handle("/embed/", d.Content)
		mux.Handle("/_pa/", d.Content)
	}
	// Slots for the auth coder's handlers.
	if d.Login != nil {
		mux.Handle("POST /login", d.Login)
	}
	if d.LoginPage != nil {
		mux.Handle("GET /login", d.LoginPage)
	}
	if d.Logout != nil {
		mux.Handle("POST /logout", d.Logout)
	}

	// Everything else: gallery (M3). Placeholder 404 for now.
	if d.Gallery != nil {
		mux.Handle("/", d.Gallery)
	} else {
		mux.Handle("/", http.NotFoundHandler())
	}

	return logRequests(d.Logger, galleryHeaderMiddleware(mux))
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

// Unwrap lets http.ResponseController reach the underlying writer (flush, SSE).
func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *statusWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// redactPath hides the page token of a tokenized path (/embed/~<token>/...).
func redactPath(p string) string {
	const pre = "/embed/~"
	if !strings.HasPrefix(p, pre) {
		return p
	}
	if i := strings.IndexByte(p[len(pre):], '/'); i >= 0 {
		return pre + "REDACTED" + p[len(pre)+i:]
	}
	return pre + "REDACTED"
}

func logRequests(l *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(sw, r)
		l.Info("request",
			"method", r.Method,
			"path", redactPath(r.URL.Path),
			"status", sw.status,
			"ms", time.Since(start).Milliseconds(),
		)
	})
}
