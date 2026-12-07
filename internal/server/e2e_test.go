package server_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ianwijma/personal-artifact/internal/api"
	"github.com/ianwijma/personal-artifact/internal/auth"
	"github.com/ianwijma/personal-artifact/internal/blob"
	"github.com/ianwijma/personal-artifact/internal/config"
	"github.com/ianwijma/personal-artifact/internal/content"
	"github.com/ianwijma/personal-artifact/internal/db"
	"github.com/ianwijma/personal-artifact/internal/server"
)

const e2ePublicURL = "http://pa.test"

func newClient(t *testing.T) *http.Client {
	t.Helper()
	jar, _ := cookiejar.New(nil)
	return &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func TestEndToEnd(t *testing.T) {
	d, err := db.Open(filepath.Join(t.TempDir(), "m.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	hash, err := auth.HashPassword("hunter2")
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{
		PublicURL: e2ePublicURL, SecretKey: bytes.Repeat([]byte("k"), 32), OwnerPassHash: hash,
		PageSandbox: true, PageSources: "claude", SessionTTL: time.Hour, ViewerTTL: time.Hour,
		PageTokenTTL: time.Hour, MaxUploadMB: 1, MaxFiles: 50, Dev: true,
	}
	store := blob.NewMem()
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	authSvc := auth.New(d, cfg)
	apiSrv := api.New(api.Deps{Config: cfg, DB: d, Blob: store, Logger: logger, Auth: authSvc})
	cs := content.New(content.Deps{Config: cfg, DB: d, Blob: store, Logger: logger, Auth: authSvc})
	ts := httptest.NewServer(server.New(server.Deps{
		DB: d, Blob: store, Logger: logger,
		API: apiSrv.Handler(), Content: cs.Handler(),
		Login: authSvc.LoginHandler(), LoginPage: authSvc.LoginPageHandler(), Logout: authSvc.LogoutHandler(),
	}))
	t.Cleanup(ts.Close)

	token, err := auth.CreateToken(t.Context(), d, "e2e")
	if err != nil {
		t.Fatal(err)
	}

	// publish
	var arch bytes.Buffer
	gz := gzip.NewWriter(&arch)
	tw := tar.NewWriter(gz)
	html := `<html><head><title>E2E</title></head><body>hello</body></html>`
	_ = tw.WriteHeader(&tar.Header{Name: "index.html", Mode: 0o644, Size: int64(len(html)), Typeflag: tar.TypeReg})
	_, _ = tw.Write([]byte(html))
	tw.Close()
	gz.Close()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	_ = mw.WriteField("meta", `{}`)
	fw, _ := mw.CreateFormFile("archive", "a.tar.gz")
	_, _ = fw.Write(arch.Bytes())
	mw.Close()
	req, _ := http.NewRequest("POST", ts.URL+"/api/v1/publish", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 201 {
		t.Fatalf("publish: %d %s", resp.StatusCode, b)
	}
	if resp.Header.Get("X-Frame-Options") != "DENY" {
		t.Errorf("API response lacks gallery headers: %v", resp.Header)
	}
	var pub struct {
		Slug string `json:"slug"`
	}
	_ = json.Unmarshal(b, &pub)
	pagePath := "/embed/" + pub.Slug + "/"

	get := func(c *http.Client, path string) *http.Response {
		t.Helper()
		r, err := c.Get(ts.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
		return r
	}

	// anonymous: redirect to login
	anon := newClient(t)
	r := get(anon, pagePath)
	if r.StatusCode != 302 || !strings.HasPrefix(r.Header.Get("Location"), "/login?next=") {
		t.Fatalf("anon: %d %q", r.StatusCode, r.Header.Get("Location"))
	}
	if r.Header.Get("X-Frame-Options") != "" {
		t.Errorf("gallery headers leaked onto /embed/")
	}
	// login page renders
	r = get(anon, r.Header.Get("Location"))
	if r.StatusCode != 200 {
		t.Fatalf("GET /login: %d", r.StatusCode)
	}

	// owner login
	owner := newClient(t)
	form := url.Values{"password": {"hunter2"}, "next": {pagePath}}
	lr, _ := http.NewRequest("POST", ts.URL+"/login", strings.NewReader(form.Encode()))
	lr.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	lr.Header.Set("Origin", e2ePublicURL)
	resp, err = owner.Do(lr)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 303 || resp.Header.Get("Location") != pagePath {
		t.Fatalf("login: %d %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	// Private HTML redirects to its tokenized path, which needs no cookie.
	r = get(owner, pagePath)
	if r.StatusCode != 302 || !strings.HasPrefix(r.Header.Get("Location"), "/embed/~") {
		t.Fatalf("owner page: %d %q", r.StatusCode, r.Header.Get("Location"))
	}
	r = get(newClient(t), r.Header.Get("Location"))
	if r.StatusCode != 200 {
		t.Fatalf("owner page (tokenized): %d", r.StatusCode)
	}
	if !strings.HasPrefix(r.Header.Get("Content-Security-Policy"), "sandbox ") {
		t.Errorf("page CSP: %q", r.Header.Get("Content-Security-Policy"))
	}

	// share mode link (as bearer)
	share := func(payload string) map[string]any {
		t.Helper()
		sr, _ := http.NewRequest("PUT", ts.URL+"/api/v1/pages/"+pub.Slug+"/share", strings.NewReader(payload))
		sr.Header.Set("Content-Type", "application/json")
		sr.Header.Set("Authorization", "Bearer "+token)
		resp, err := http.DefaultClient.Do(sr)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		m := map[string]any{}
		_ = json.NewDecoder(resp.Body).Decode(&m)
		if resp.StatusCode != 200 {
			t.Fatalf("share: %d %v", resp.StatusCode, m)
		}
		return m
	}
	m := share(`{"mode":"link"}`)
	su, _ := m["secret_url"].(string)
	if su == "" {
		t.Fatalf("no secret_url: %v", m)
	}
	secretPath := strings.TrimPrefix(su, e2ePublicURL)

	visitor := newClient(t)
	r = get(visitor, secretPath)
	if r.StatusCode != 302 || r.Header.Get("Location") != "/page/"+pub.Slug {
		t.Fatalf("secret: %d %q", r.StatusCode, r.Header.Get("Location"))
	}
	r = get(visitor, pagePath)
	if r.StatusCode != 302 || !strings.HasPrefix(r.Header.Get("Location"), "/embed/~") {
		t.Fatalf("grant page: %d %q", r.StatusCode, r.Header.Get("Location"))
	}

	// rotate: old grant (and old secret) stop working
	share(`{"mode":"link","rotate":true}`)
	if r = get(visitor, pagePath); r.StatusCode != 302 {
		t.Fatalf("after rotate: %d", r.StatusCode)
	}
	// back to private: a fresh grant would not work either
	share(`{"mode":"private"}`)
	if r = get(visitor, pagePath); r.StatusCode != 302 {
		t.Fatalf("after private: %d", r.StatusCode)
	}
}
