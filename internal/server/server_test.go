package server

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ianwijma/personal-artifact/internal/blob"
	"github.com/ianwijma/personal-artifact/internal/db"
)

func tag(s string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(s))
	})
}

func newDeps(t *testing.T) Deps {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "meta.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	return Deps{
		DB:      d,
		Blob:    blob.NewMem(),
		Logger:  slog.New(slog.NewJSONHandler(io.Discard, nil)),
		API:     tag("api"),
		Content: tag("content"),
	}
}

func do(h http.Handler, method, path string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, path, nil))
	return rec
}

func TestRouting(t *testing.T) {
	deps := newDeps(t)
	deps.Login = tag("login")
	deps.Logout = tag("logout")
	h := New(deps)

	tests := []struct {
		method, path string
		code         int
		body         string
	}{
		{"GET", "/api/v1/whoami", 200, "api"},
		{"POST", "/api/v1/publish", 200, "api"},
		{"GET", "/page/foo", 200, "content"},
		{"GET", "/full/foo", 200, "content"},
		{"GET", "/embed/foo/", 200, "content"},
		{"GET", "/embed/foo@2/x.css", 200, "content"},
		{"GET", "/_pa/assets/a.js", 200, "content"},
		{"POST", "/login", 200, "login"},
		{"POST", "/logout", 200, "logout"},
		{"GET", "/", 404, ""},
		{"GET", "/gallery/anything", 404, ""},
	}
	for _, tc := range tests {
		rec := do(h, tc.method, tc.path)
		if rec.Code != tc.code {
			t.Errorf("%s %s: code %d, want %d", tc.method, tc.path, rec.Code, tc.code)
		}
		if tc.body != "" && rec.Body.String() != tc.body {
			t.Errorf("%s %s: body %q, want %q", tc.method, tc.path, rec.Body.String(), tc.body)
		}
	}
}

func TestGalleryHeaders(t *testing.T) {
	deps := newDeps(t)
	deps.LoginPage = tag("loginpage")
	h := New(deps)
	want := map[string]string{
		"Strict-Transport-Security": "max-age=31536000",
		"X-Frame-Options":           "DENY",
		"Content-Security-Policy":   "default-src 'self'; img-src 'self' data:; object-src 'none'; base-uri 'none'; frame-ancestors 'none'",
		"X-Content-Type-Options":    "nosniff",
		"Referrer-Policy":           "same-origin",
	}
	for _, p := range []string{"/api/v1/whoami", "/healthz", "/readyz", "/login", "/", "/page/x", "/full/x"} {
		rec := do(h, "GET", p)
		for k, v := range want {
			if got := rec.Header().Get(k); got != v {
				t.Errorf("%s %s = %q, want %q", p, k, got, v)
			}
		}
	}
	for _, p := range []string{"/embed/x/", "/_pa/assets/a.js"} {
		rec := do(h, "GET", p)
		for k := range want {
			if rec.Header().Get(k) != "" {
				t.Errorf("%s: unexpected %s", p, k)
			}
		}
	}
}

func TestLoginNotMountedWhenNil(t *testing.T) {
	h := New(newDeps(t))
	if rec := do(h, "POST", "/login"); rec.Code != 404 {
		t.Errorf("POST /login without handler: %d, want 404", rec.Code)
	}
}

func TestHealthz(t *testing.T) {
	rec := do(New(newDeps(t)), "GET", "/healthz")
	if rec.Code != 200 || !strings.HasPrefix(rec.Body.String(), "ok") {
		t.Errorf("healthz: %d %q", rec.Code, rec.Body.String())
	}
}

func TestReadyz(t *testing.T) {
	deps := newDeps(t)
	h := New(deps)
	if rec := do(h, "GET", "/readyz"); rec.Code != 200 {
		t.Errorf("readyz ready: %d", rec.Code)
	}
	deps.DB.Close()
	if rec := do(h, "GET", "/readyz"); rec.Code != 503 {
		t.Errorf("readyz db closed: %d, want 503", rec.Code)
	}
}
