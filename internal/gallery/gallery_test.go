package gallery_test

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
	"github.com/ianwijma/personal-artifact/internal/db"
	"github.com/ianwijma/personal-artifact/internal/gallery"
	"github.com/ianwijma/personal-artifact/internal/server"
)

const publicURL = "https://pa.example"

type env struct {
	t     *testing.T
	ts    *httptest.Server
	token string
	db    *db.DB
}

func newEnv(t *testing.T) *env {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "meta.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	hash, err := auth.HashPassword("hunter2")
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{
		PublicURL: publicURL, SecretKey: bytes.Repeat([]byte("k"), 32), OwnerPassHash: hash,
		SessionTTL: time.Hour, MaxUploadMB: 1, MaxFiles: 50, Dev: true, DataMaxValKB: 64, DataMaxKBPage: 1024,
	}
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	a := auth.New(d, cfg)
	apiH := api.New(api.Deps{Config: cfg, DB: d, Blob: blob.NewMem(), Logger: logger, Auth: a}).Handler()
	g := gallery.New(gallery.Deps{Auth: a, API: apiH, Logger: logger})
	ts := httptest.NewServer(server.New(server.Deps{
		DB: d, Blob: blob.NewMem(), Logger: logger, API: apiH, Gallery: g.Handler(),
		Login: a.LoginHandler(), LoginPage: g.LoginPage(), Logout: g.Logout(),
	}))
	t.Cleanup(ts.Close)
	tok, err := auth.CreateToken(t.Context(), d, "laptop")
	if err != nil {
		t.Fatal(err)
	}
	return &env{t: t, ts: ts, token: tok, db: d}
}

// publish creates a page through the API with the bearer token.
func (e *env) publish(slug, title, tags string) {
	e.t.Helper()
	var arch bytes.Buffer
	gz := gzip.NewWriter(&arch)
	tw := tar.NewWriter(gz)
	html := "<html><head><title>" + title + "</title></head><body>hi</body></html>"
	_ = tw.WriteHeader(&tar.Header{Name: "index.html", Mode: 0o644, Size: int64(len(html)), Typeflag: tar.TypeReg})
	_, _ = tw.Write([]byte(html))
	tw.Close()
	gz.Close()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	// The server gives the ID: update by id when the page exists, else create and rename for the test.
	idField := ""
	_, getErr := e.db.GetPageBySlug(e.t.Context(), slug)
	exists := getErr == nil
	if exists {
		idField = `"id":"` + slug + `",`
	}
	_ = mw.WriteField("meta", `{`+idField+`"title":"`+title+`","tags":[`+tags+`]}`)
	fw, _ := mw.CreateFormFile("archive", "a.tar.gz")
	_, _ = fw.Write(arch.Bytes())
	mw.Close()
	req, _ := http.NewRequest("POST", e.ts.URL+"/api/v1/publish", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+e.token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	rb, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 201 && resp.StatusCode != 200 {
		e.t.Fatalf("publish %s: %d", slug, resp.StatusCode)
	}
	if !exists {
		var out struct {
			Slug string `json:"slug"`
		}
		_ = json.Unmarshal(rb, &out)
		if _, err := e.db.ExecContext(e.t.Context(), `UPDATE pages SET slug = ? WHERE slug = ?`, slug, out.Slug); err != nil {
			e.t.Fatal(err)
		}
	}
}

// client is a cookie-keeping client that does not follow redirects.
func newClient() *http.Client {
	jar, _ := cookiejar.New(nil)
	return &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func (e *env) login(c *http.Client) {
	e.t.Helper()
	resp, err := c.PostForm(e.ts.URL+"/login", url.Values{"password": {"hunter2"}})
	if err != nil {
		e.t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 303 {
		e.t.Fatalf("login: %d", resp.StatusCode)
	}
}

func (e *env) get(c *http.Client, path string) (*http.Response, string) {
	e.t.Helper()
	resp, err := c.Get(e.ts.URL + path)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp, string(b)
}

// act sends a same-origin API call as the browser JS would.
func (e *env) act(c *http.Client, method, path, body string) int {
	e.t.Helper()
	req, _ := http.NewRequest(method, e.ts.URL+path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", publicURL)
	resp, err := c.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

func TestRequiresLogin(t *testing.T) {
	e := newEnv(t)
	c := newClient()
	for _, p := range []string{"/", "/details/x", "/trash", "/tokens"} {
		resp, _ := e.get(c, p)
		if resp.StatusCode != 302 || !strings.HasPrefix(resp.Header.Get("Location"), "/login?next=") {
			t.Errorf("%s: %d %q", p, resp.StatusCode, resp.Header.Get("Location"))
		}
	}
	resp, body := e.get(c, "/login?next=/trash")
	if resp.StatusCode != 200 || !strings.Contains(body, `name="password"`) || !strings.Contains(body, `value="/trash"`) {
		t.Errorf("login page: %d %q", resp.StatusCode, body)
	}
}

func TestListFiltersAndHeaders(t *testing.T) {
	e := newEnv(t)
	e.publish("alpha-page", "Alpha Report", `"finance"`)
	e.publish("beta-page", "Beta Notes", `"ideas"`)
	c := newClient()
	e.login(c)

	resp, body := e.get(c, "/")
	if resp.StatusCode != 200 || !strings.Contains(body, "Alpha Report") || !strings.Contains(body, "beta-page") ||
		!strings.Contains(body, "laptop") {
		t.Fatalf("list: %d %q", resp.StatusCode, body)
	}
	if csp := resp.Header.Get("Content-Security-Policy"); !strings.HasPrefix(csp, "default-src 'self'") {
		t.Errorf("CSP: %q", csp)
	}
	if strings.Contains(body, "<script>") || strings.Contains(body, "style=") {
		t.Errorf("inline script or style in list page")
	}

	_, body = e.get(c, "/?q=alpha")
	if !strings.Contains(body, "Alpha Report") || strings.Contains(body, "Beta Notes") {
		t.Errorf("q filter: %q", body)
	}
	_, body = e.get(c, "/?tag=ideas")
	if strings.Contains(body, "Alpha Report") || !strings.Contains(body, "Beta Notes") {
		t.Errorf("tag filter: %q", body)
	}
	_, body = e.get(c, "/?account=laptop")
	if !strings.Contains(body, "Alpha Report") {
		t.Errorf("account filter: %q", body)
	}
	_, body = e.get(c, "/?account=owner")
	if strings.Contains(body, "Alpha Report") {
		t.Errorf("account filter owner: %q", body)
	}

	for _, p := range []string{"/static/app.js", "/static/style.css"} {
		if resp, _ := e.get(c, p); resp.StatusCode != 200 {
			t.Errorf("%s: %d", p, resp.StatusCode)
		}
	}
}

func TestReview(t *testing.T) {
	e := newEnv(t)
	e.publish("rev", "Review Me", "")
	if resp, _ := e.get(newClient(), "/review/rev"); resp.StatusCode != 302 {
		t.Errorf("no session: %d", resp.StatusCode)
	}
	c := newClient()
	e.login(c)
	resp, body := e.get(c, "/review/rev")
	if resp.StatusCode != 200 || !strings.Contains(body, `src="/page/rev/?_pa=review"`) || !strings.Contains(body, `/static/review.js`) {
		t.Fatalf("review: %d %q", resp.StatusCode, body)
	}
	if _, body = e.get(c, "/review/rev?v=1"); !strings.Contains(body, `src="/page/rev@1/?_pa=review"`) {
		t.Errorf("?v=1 did not frame @1: %q", body)
	}
	if _, body = e.get(c, "/review/rev?v=9"); !strings.Contains(body, `src="/page/rev/?_pa=review"`) {
		t.Errorf("unknown version should frame current: %q", body)
	}
	if resp, _ = e.get(c, "/review/nope"); resp.StatusCode != 404 {
		t.Errorf("unknown page: %d", resp.StatusCode)
	}
	if resp, _ = e.get(c, "/static/review.js"); resp.StatusCode != 200 {
		t.Errorf("review.js: %d", resp.StatusCode)
	}
	// The owner session can comment (author owner) and the details page links to review.
	if code := e.act(c, "POST", "/api/v1/pages/rev/comments", `{"body":"hi"}`); code != 201 {
		t.Errorf("owner comment: %d", code)
	}
	if _, body = e.get(c, "/details/rev"); !strings.Contains(body, `/review/rev`) {
		t.Errorf("details lacks review link")
	}
}

func TestCompareAndPrintLinks(t *testing.T) {
	e := newEnv(t)
	e.publish("cp", "Cmp", "")
	e.publish("cp", "Cmp two", "")
	c := newClient()
	e.login(c)
	_, body := e.get(c, "/details/cp")
	for _, want := range []string{`/page/cp/?_pa=print`, `target="_blank"`, `action="/compare/cp"`, `<select name="a">`} {
		if !strings.Contains(body, want) {
			t.Errorf("details lacks %q", want)
		}
	}
	if resp, _ := e.get(c, "/compare/cp?a=1&b=x"); resp.StatusCode != 400 {
		t.Errorf("bad compare: %d", resp.StatusCode)
	}
	if resp, _ := e.get(newClient(), "/compare/cp?a=1&b=2"); resp.StatusCode != 302 {
		t.Errorf("no session: %d", resp.StatusCode)
	}
}

func TestDetailsTrashRestore(t *testing.T) {
	e := newEnv(t)
	e.publish("alpha-page", "Alpha Report", `"finance"`)
	c := newClient()
	e.login(c)

	resp, body := e.get(c, "/details/alpha-page")
	if resp.StatusCode != 200 || !strings.Contains(body, "Alpha Report") || !strings.Contains(body, "Versions") {
		t.Fatalf("details: %d %q", resp.StatusCode, body)
	}
	if resp, _ := e.get(c, "/details/nope"); resp.StatusCode != 404 {
		t.Errorf("unknown page: %d", resp.StatusCode)
	}

	if code := e.act(c, "PUT", "/api/v1/pages/alpha-page/share", `{"mode":"link"}`); code != 200 {
		t.Fatalf("share: %d", code)
	}
	if _, body = e.get(c, "/details/alpha-page"); !strings.Contains(body, "/_pa/s/alpha-page/") {
		t.Errorf("secret URL not shown in link mode")
	} else if !strings.Contains(body, "Link never expires") {
		t.Errorf("link expiry state not shown")
	}
	if code := e.act(c, "PUT", "/api/v1/pages/alpha-page/share", `{"mode":"link","expire":"7d"}`); code != 200 {
		t.Fatalf("share expire: %d", code)
	}
	if _, body = e.get(c, "/details/alpha-page"); !strings.Contains(body, "Link expires") {
		t.Errorf("link expiry not shown")
	}
	if _, body = e.get(c, "/?sort=views"); !strings.Contains(body, "<th>Views</th>") {
		t.Errorf("views column missing: %q", body)
	}

	if _, body = e.get(c, "/details/alpha-page"); !strings.Contains(body, "No data stored") {
		t.Errorf("data panel missing")
	}
	if code := e.act(c, "PUT", "/api/v1/pages/alpha-page/data/k1", `{"x":1}`); code != 200 {
		t.Fatalf("put data: %d", code)
	}
	if _, body = e.get(c, "/details/alpha-page"); !strings.Contains(body, "<code>k1</code>") || !strings.Contains(body, "Clear all") {
		t.Errorf("data panel does not list the key: %q", body)
	}

	if code := e.act(c, "DELETE", "/api/v1/pages/alpha-page", ""); code != 200 {
		t.Fatalf("trash: %d", code)
	}
	if _, body = e.get(c, "/"); strings.Contains(body, "Alpha Report") {
		t.Errorf("trashed page still listed")
	}
	if _, body = e.get(c, "/trash"); !strings.Contains(body, "alpha-page") || !strings.Contains(body, "Restore") {
		t.Errorf("trash page: %q", body)
	}
	if code := e.act(c, "POST", "/api/v1/pages/alpha-page/restore", ""); code != 200 {
		t.Fatalf("restore: %d", code)
	}
	if _, body = e.get(c, "/"); !strings.Contains(body, "Alpha Report") {
		t.Errorf("restored page not listed")
	}
}

func TestSecretsPage(t *testing.T) {
	e := newEnv(t)
	e.publish("alpha-page", "Alpha Report", `"finance"`)
	c := newClient()
	e.login(c)
	if resp, body := e.get(c, "/secrets"); resp.StatusCode != 200 || !strings.Contains(body, "No secrets") {
		t.Fatalf("secrets: %d %q", resp.StatusCode, body)
	}
	const val = "sk-gallery-secret-77"
	if code := e.act(c, "POST", "/api/v1/secrets", `{"name":"gh","value":"`+val+`","upstream_base":"https://api.example.com","inject_kind":"header","inject_name":"Authorization","inject_template":"Bearer {{value}}"}`); code != 201 {
		t.Fatalf("create: %d", code)
	}
	if code := e.act(c, "PUT", "/api/v1/secrets/gh/pages/alpha-page", ""); code != 200 {
		t.Fatalf("attach: %d", code)
	}
	resp, body := e.get(c, "/secrets")
	if resp.StatusCode != 200 || !strings.Contains(body, "<code>gh</code>") || !strings.Contains(body, "<code>alpha-page</code>") || !strings.Contains(body, "Detach") {
		t.Errorf("secrets list: %q", body)
	}
	if strings.Contains(body, val) {
		t.Error("secret value rendered in the gallery")
	}
}

func TestTokensAndLogout(t *testing.T) {
	e := newEnv(t)
	c := newClient()
	e.login(c)
	if code := e.act(c, "POST", "/api/v1/tokens", `{"label":"ci-box"}`); code != 201 {
		t.Fatalf("create token: %d", code)
	}
	_, body := e.get(c, "/tokens")
	if !strings.Contains(body, "ci-box") || !strings.Contains(body, "Revoke") {
		t.Errorf("tokens page: %q", body)
	}

	bad, err := c.PostForm(e.ts.URL+"/logout", nil)
	if err != nil {
		t.Fatal(err)
	}
	bad.Body.Close()
	if bad.StatusCode != 403 {
		t.Errorf("logout without Origin: %d", bad.StatusCode)
	}
	req, _ := http.NewRequest("POST", e.ts.URL+"/logout", nil)
	req.Header.Set("Origin", publicURL)
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 303 || resp.Header.Get("Location") != "/login" {
		t.Errorf("logout: %d %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	if resp, _ := e.get(c, "/"); resp.StatusCode != 302 {
		t.Errorf("after logout: %d", resp.StatusCode)
	}
}
