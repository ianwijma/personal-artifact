package content

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ianwijma/personal-artifact/internal/auth"
	"github.com/ianwijma/personal-artifact/internal/blob"
	"github.com/ianwijma/personal-artifact/internal/config"
	"github.com/ianwijma/personal-artifact/internal/db"
)

var secretKey = []byte("0123456789abcdef0123456789abcdef")

type env struct {
	t     *testing.T
	db    *db.DB
	blob  blob.Store
	srv   *Server
	h     http.Handler
	auth  *auth.Auth
	now   time.Time
	owner *http.Cookie
}

func newEnv(t *testing.T, mut func(*config.Config)) *env {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "m.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	hash, err := auth.HashPassword("owner-pw")
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{
		PublicURL: "https://pa.example", SecretKey: secretKey, OwnerPassHash: hash,
		PageSandbox: true, PageSources: "claude", SessionTTL: time.Hour, ViewerTTL: 24 * time.Hour,
		PageTokenTTL: 24 * time.Hour,
	}
	if mut != nil {
		mut(&cfg)
	}
	e := &env{t: t, db: d, blob: blob.NewMem(), now: time.Now()}
	e.auth = auth.New(d, cfg)
	e.srv = New(Deps{Config: cfg, DB: d, Blob: e.blob, Now: func() time.Time { return e.now }, Auth: e.auth})
	e.h = e.srv.Handler()

	// Owner session through the real login handler.
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/login", strings.NewReader(url.Values{"password": {"owner-pw"}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	e.auth.LoginHandler().ServeHTTP(rec, req)
	for _, c := range rec.Result().Cookies() {
		if c.Name == e.auth.SessionCookieName() {
			e.owner = c
		}
	}
	if e.owner == nil {
		t.Fatal("no owner session")
	}
	return e
}

// seed creates a page with one version made of files (path -> body). Entry is index.html.
func (e *env) seed(slug, mode string, files map[string]string) db.Page {
	e.t.Helper()
	ctx := context.Background()
	id, err := e.db.CreatePage(ctx, slug, slug, nil)
	if err != nil {
		e.t.Fatal(err)
	}
	v, err := e.db.CreateVersion(ctx, db.Version{PageID: id, Kind: "site", Entry: "index.html", ManifestHash: slug + "-m"})
	if err != nil {
		e.t.Fatal(err)
	}
	var vfs []db.VersionFile
	for path, body := range files {
		sum := sha256.Sum256([]byte(body))
		sha := hex.EncodeToString(sum[:])
		if err := e.blob.Put(ctx, blob.BlobKey(sha), strings.NewReader(body), int64(len(body)), ""); err != nil {
			e.t.Fatal(err)
		}
		ct := "text/html; charset=utf-8"
		if strings.HasSuffix(path, ".js") {
			ct = "text/javascript; charset=utf-8"
		} else if strings.HasSuffix(path, ".css") {
			ct = "text/css; charset=utf-8"
		}
		vfs = append(vfs, db.VersionFile{Path: path, BlobSHA256: sha, Size: int64(len(body)), ContentType: ct, Role: "source"})
	}
	if err := e.db.InsertVersionFiles(ctx, v.ID, vfs); err != nil {
		e.e(err)
	}
	cur := v.Number
	if err := e.db.UpdatePage(ctx, id, db.PagePatch{CurrentVersion: &cur, ShareMode: &mode}); err != nil {
		e.e(err)
	}
	p, _ := e.db.GetPageByID(ctx, id)
	return p
}

func (e *env) e(err error) {
	e.t.Helper()
	e.t.Fatal(err)
}

// setMode changes mode and bumps the epoch, like a share change does.
func (e *env) setMode(id int64, mode, passHash string) {
	e.t.Helper()
	err := e.db.UpdatePage(context.Background(), id, db.PagePatch{ShareMode: &mode, PasswordHash: &passHash, BumpEpoch: true})
	if err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) get(path string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	return e.do("GET", path, cookies...)
}

func (e *env) do(method, path string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(method, path, nil)
	for _, c := range cookies {
		req.AddCookie(c)
	}
	e.h.ServeHTTP(rec, req)
	return rec
}

func (e *env) grant(p db.Page, kind string, epoch int64) *http.Cookie {
	return &http.Cookie{
		Name:  auth.GrantCookieName(p.Slug, false),
		Value: auth.SignGrant(secretKey, auth.PageKey(p.Slug, p.ID, p.CreatedAt), kind, epoch, e.now.Add(time.Hour).Unix()),
	}
}

const (
	wantSandbox = "sandbox allow-scripts allow-forms allow-popups allow-popups-to-escape-sandbox allow-modals allow-downloads"
	wantSources = "default-src 'self' data: blob:; " +
		"script-src 'self' 'unsafe-inline' 'unsafe-eval' https://cdnjs.cloudflare.com https://cdn.jsdelivr.net https://unpkg.com https://cdn.tailwindcss.com https://code.jquery.com; " +
		"style-src 'self' 'unsafe-inline' https://fonts.googleapis.com; " +
		"font-src 'self' data: https://fonts.gstatic.com; " +
		"img-src 'self' data: blob: https:; media-src 'self' data: blob: https:; " +
		"connect-src 'self' data: blob: https: wss:; " +
		"frame-ancestors 'self'; base-uri 'self'; form-action 'self'"
)

func TestPageCSP(t *testing.T) {
	base := config.Config{PageSandbox: true, PageSources: "claude"}
	sb, src := PageCSP(base)
	if sb != wantSandbox || src != wantSources {
		t.Fatalf("default:\n%q\n%q", sb, src)
	}
	for _, d := range []string{"img-src", "media-src", "connect-src"} {
		if !strings.Contains(src, d+" ") || !strings.Contains(src, "https:") {
			t.Errorf("%s missing https:", d)
		}
	}

	extra := base
	extra.PageSourcesExtra = []string{"https://a.example", "https://b.example"}
	_, src = PageCSP(extra)
	want := strings.NewReplacer(
		"https://code.jquery.com;", "https://code.jquery.com https://a.example https://b.example;",
		"https://fonts.googleapis.com;", "https://fonts.googleapis.com https://a.example https://b.example;",
		"https://fonts.gstatic.com;", "https://fonts.gstatic.com https://a.example https://b.example;",
	).Replace(wantSources)
	if src != want {
		t.Fatalf("extra:\n%q\n%q", src, want)
	}
	if strings.Count(src, "a.example") != 3 {
		t.Errorf("extra must land in script, style and font only: %q", src)
	}

	open := base
	open.PageSources = "open"
	if sb, src = PageCSP(open); sb != wantSandbox || src != "" {
		t.Errorf("open: %q %q", sb, src)
	}
	off := base
	off.PageSandbox = false
	if sb, src = PageCSP(off); sb != "" || src != wantSources {
		t.Errorf("sandbox off: %q %q", sb, src)
	}
}

func TestPageHeadersExact(t *testing.T) {
	e := newEnv(t, nil)
	p := e.seed("pub", db.SharePublic, map[string]string{"index.html": "<h1>hi</h1>"})
	sum := sha256.Sum256([]byte("<h1>hi</h1>"))
	etag := `"` + hex.EncodeToString(sum[:]) + `"`

	check := func(path, cc string, vary []string) {
		t.Helper()
		rec := e.get(path)
		if rec.Code != 200 {
			t.Fatalf("%s: %d", path, rec.Code)
		}
		h := rec.Header()
		want := map[string][]string{
			"Content-Security-Policy": {wantSandbox, wantSources},
			"X-Content-Type-Options":  {"nosniff"},
			"Referrer-Policy":         {"no-referrer"},
			"Permissions-Policy":      {"camera=(), microphone=(), geolocation=(), usb=(), payment=()"},
			"X-Robots-Tag":            {"noindex, nofollow"},
			"Cache-Control":           {cc},
			"Vary":                    vary,
			"Etag":                    {etag},
			"Content-Type":            {"text/html; charset=utf-8"},
		}
		for k, v := range want {
			got := h.Values(k)
			if strings.Join(got, "|") != strings.Join(v, "|") {
				t.Errorf("%s %s = %q, want %q", path, k, got, v)
			}
		}
		if h.Get("Set-Cookie") != "" {
			t.Errorf("%s sets a cookie", path)
		}
		if rec.Body.String() != "<h1>hi</h1>" {
			t.Errorf("body %q", rec.Body.String())
		}
	}
	check("/embed/pub/", "public, no-cache", nil)
	check("/embed/pub@1/", "public, no-cache", nil) // M4: HTML is always no-cache

	// Non-HTML files on version paths keep the immutable rule.
	e.seed("assets", db.SharePublic, map[string]string{"index.html": "<h1>hi</h1>", "app.js": "var a=1;"})
	if cc := e.get("/embed/assets@1/app.js").Header().Get("Cache-Control"); cc != "max-age=31536000, immutable" {
		t.Errorf("public version asset: %q", cc)
	}

	// Non-public, owner: private caches, Vary: Cookie.
	e.setMode(p.ID, db.SharePrivate, "")
	rec := e.get("/embed/pub/", e.owner)
	if rec.Header().Get("Cache-Control") != "private, no-cache" || rec.Header().Get("Vary") != "Cookie" {
		t.Errorf("private: %v", rec.Header())
	}
	rec = e.get("/embed/pub@1/", e.owner)
	if rec.Header().Get("Cache-Control") != "private, no-cache" {
		t.Errorf("private version html: %v", rec.Header())
	}

	// If-None-Match -> 304.
	// (non-public HTML first redirects to its tokenized path)
	rec = e.get("/embed/pub/", e.owner)
	loc := rec.Header().Get("Location")
	if rec.Code != 302 || !strings.HasPrefix(loc, "/embed/~") {
		t.Fatalf("private html redirect: %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	req := httptest.NewRequest("GET", loc, nil)
	req.Header.Set("If-None-Match", etag)
	e.h.ServeHTTP(rec, req)
	if rec.Code != 304 {
		t.Errorf("etag: %d", rec.Code)
	}
}

// D42: a page in the locked frame (opaque origin) can fetch its own files.
func TestOwnFilesCORS(t *testing.T) {
	e := newEnv(t, nil)
	e.seed("pub", db.SharePublic, map[string]string{"index.html": "x", "data.js": "1"})
	e.seed("priv", db.SharePrivate, map[string]string{"index.html": "x", "data.js": "1"})

	loc := e.get("/embed/priv/", e.owner).Header().Get("Location")
	if !strings.HasPrefix(loc, "/embed/~") {
		t.Fatalf("no tokenized redirect: %q", loc)
	}
	// Public file, tokenized file (no cookie), the redirect itself, and a denied request.
	for _, path := range []string{"/embed/pub/data.js", loc + "data.js", "/embed/priv/", "/embed/priv/data.js"} {
		if got := e.get(path).Header().Get("Access-Control-Allow-Origin"); got != "*" {
			t.Errorf("%s: Access-Control-Allow-Origin = %q", path, got)
		}
	}
	if rec := e.get(loc + "data.js"); rec.Code != 200 || rec.Body.String() != "1" {
		t.Errorf("tokenized file: %d %q", rec.Code, rec.Body.String())
	}
	// Never credentials: a cookie-checked path must stay unreadable cross-site.
	if got := e.get("/embed/priv/data.js", e.owner).Header().Get("Access-Control-Allow-Credentials"); got != "" {
		t.Errorf("Access-Control-Allow-Credentials = %q", got)
	}

	rec := e.do("OPTIONS", loc+"data.js")
	h := rec.Header()
	if rec.Code != 204 || h.Get("Access-Control-Allow-Origin") != "*" ||
		h.Get("Access-Control-Allow-Methods") != "GET, HEAD" || h.Get("Access-Control-Allow-Headers") != "*" {
		t.Errorf("preflight: %d %v", rec.Code, h)
	}
}

func TestSandboxOffAndOpenHeaders(t *testing.T) {
	e := newEnv(t, func(c *config.Config) { c.PageSandbox = false; c.PageSources = "open" })
	e.seed("pub", db.SharePublic, map[string]string{"index.html": "x"})
	if v := e.get("/embed/pub/").Header().Values("Content-Security-Policy"); len(v) != 0 {
		t.Errorf("CSP sent: %q", v)
	}
}

func TestRouting(t *testing.T) {
	e := newEnv(t, nil)
	p := e.seed("site", db.SharePublic, map[string]string{
		"index.html":      "root",
		"about.html":      "about",
		"docs/index.html": "docs",
		"app.js":          "js()",
		"404.html":        "custom404",
	})
	// second version, only index.
	ctx := context.Background()
	v2, _ := e.db.CreateVersion(ctx, db.Version{PageID: p.ID, Kind: "html", Entry: "index.html", ManifestHash: "m2"})
	sum := sha256.Sum256([]byte("v2"))
	sha := hex.EncodeToString(sum[:])
	_ = e.blob.Put(ctx, blob.BlobKey(sha), strings.NewReader("v2"), 2, "")
	_ = e.db.InsertVersionFiles(ctx, v2.ID, []db.VersionFile{{Path: "index.html", BlobSHA256: sha, Size: 2, ContentType: "text/html"}})
	two := int64(2)
	_ = e.db.UpdatePage(ctx, p.ID, db.PagePatch{CurrentVersion: &two})

	cases := []struct {
		path string
		code int
		body string
		loc  string
	}{
		{"/embed/site/", 200, "v2", ""},
		{"/embed/site@1/", 200, "root", ""},
		{"/embed/site@2/", 200, "v2", ""},
		{"/embed/site@1/about", 200, "about", ""},
		{"/embed/site@1/about.html", 200, "about", ""},
		{"/embed/site@1/docs/", 200, "docs", ""},
		{"/embed/site@1/docs", 301, "", "/embed/site@1/docs/"},
		{"/embed/site", 301, "", "/embed/site/"},
		{"/embed/site@1", 301, "", "/embed/site@1/"},
		{"/embed/site@1/nope", 404, "custom404", ""},
		{"/embed/site@2/nope", 404, "404 page not found\n", ""},
		{"/embed/site@9/", 404, "404 page not found\n", ""},
		{"/embed/site@0/", 404, "404 page not found\n", ""},
		{"/embed/Bad_ID/", 404, "404 page not found\n", ""},
		{"/embed/", 404, "404 page not found\n", ""},
	}
	for _, c := range cases {
		rec := e.get(c.path)
		if rec.Code != c.code || (c.body != "" && rec.Body.String() != c.body) || rec.Header().Get("Location") != c.loc {
			t.Errorf("%s: %d %q loc=%q", c.path, rec.Code, rec.Body.String(), rec.Header().Get("Location"))
		}
		if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("%s: no nosniff", c.path)
		}
	}
	if ct := e.get("/embed/site@1/app.js").Header().Get("Content-Type"); ct != "text/javascript; charset=utf-8" {
		t.Errorf("content type %q", ct)
	}
	if rec := e.do("HEAD", "/embed/site@1/"); rec.Code != 200 || rec.Body.Len() != 0 {
		t.Errorf("HEAD %d %d", rec.Code, rec.Body.Len())
	}
	if rec := e.do("POST", "/embed/site@1/"); rec.Code != 405 {
		t.Errorf("POST %d", rec.Code)
	}
	if rec := e.get("/_pa/assets/markdown.css"); rec.Code != 200 || !strings.Contains(rec.Header().Get("Content-Type"), "text/css") {
		t.Errorf("assets %d %v", rec.Code, rec.Header())
	}
	if rec := e.get("/_pa/unknown"); rec.Code != 404 {
		t.Errorf("unknown helper %d", rec.Code)
	}
}

func TestTrashedAndExpired(t *testing.T) {
	e := newEnv(t, nil)
	p := e.seed("gone", db.SharePublic, map[string]string{"index.html": "x"})
	if err := e.db.TrashPage(context.Background(), p.ID, db.TrashManual); err != nil {
		t.Fatal(err)
	}
	if rec := e.get("/embed/gone/", e.owner); rec.Code != 410 {
		t.Errorf("owner trashed: %d", rec.Code)
	}
	if rec := e.get("/embed/gone/"); rec.Code != 302 || rec.Header().Get("Location") != "/login?next=/page/gone" {
		t.Errorf("anon trashed: %d %v", rec.Code, rec.Header())
	}
	if rec := e.get("/embed/nothing/", e.owner); rec.Code != 404 {
		t.Errorf("owner unknown: %d", rec.Code)
	}

	// Expired but not swept: treated as trashed.
	q := e.seed("exp", db.SharePublic, map[string]string{"index.html": "x"})
	past := e.now.Unix() - 10
	_ = e.db.UpdatePage(context.Background(), q.ID, db.PagePatch{ExpiresAt: &past})
	if rec := e.get("/embed/exp/", e.owner); rec.Code != 410 {
		t.Errorf("owner expired: %d", rec.Code)
	}
	if rec := e.get("/embed/exp/"); rec.Code != 302 {
		t.Errorf("anon expired: %d", rec.Code)
	}
}

func TestAccessMatrix(t *testing.T) {
	e := newEnv(t, nil)
	pwHash, _ := auth.HashPassword("page-pw")
	login := "/login?next=/page/m"
	pwLogin := "/_pa/login/m"

	type row struct {
		name   string
		cookie func(p db.Page) *http.Cookie
		want   map[string]string // mode -> "200" or redirect location
	}
	rows := []row{
		{"owner", func(db.Page) *http.Cookie { return e.owner },
			map[string]string{"private": "200", "link": "200", "password": "200", "public": "200"}},
		{"no cookie", func(db.Page) *http.Cookie { return nil },
			map[string]string{"private": login, "link": login, "password": pwLogin, "public": "200"}},
		{"valid link grant", func(p db.Page) *http.Cookie { return e.grant(p, auth.GrantLink, p.ShareEpoch) },
			map[string]string{"private": login, "link": "200", "password": pwLogin, "public": "200"}},
		{"valid password grant", func(p db.Page) *http.Cookie { return e.grant(p, auth.GrantPassword, p.ShareEpoch) },
			map[string]string{"private": login, "link": login, "password": "200", "public": "200"}},
		{"stale epoch grant", func(p db.Page) *http.Cookie { return e.grant(p, auth.GrantLink, p.ShareEpoch-1) },
			map[string]string{"private": login, "link": login, "password": pwLogin, "public": "200"}},
		{"expired grant", func(p db.Page) *http.Cookie {
			c := e.grant(p, auth.GrantLink, p.ShareEpoch)
			c.Value = auth.SignGrant(secretKey, auth.PageKey(p.Slug, p.ID, p.CreatedAt), auth.GrantLink, p.ShareEpoch, e.now.Unix()-1)
			return c
		}, map[string]string{"private": login, "link": login, "password": pwLogin, "public": "200"}},
		{"garbage grant", func(p db.Page) *http.Cookie {
			return &http.Cookie{Name: auth.GrantCookieName(p.Slug, false), Value: "x.y"}
		}, map[string]string{"private": login, "link": login, "password": pwLogin, "public": "200"}},
	}
	p := e.seed("m", db.SharePrivate, map[string]string{"index.html": "ok"})
	for _, mode := range []string{"private", "link", "password", "public"} {
		e.setMode(p.ID, mode, pwHash)
		cur, _ := e.db.GetPageByID(context.Background(), p.ID)
		for _, r := range rows {
			var rec *httptest.ResponseRecorder
			if c := r.cookie(cur); c != nil {
				rec = e.getFollow("/embed/m/", c)
			} else {
				rec = e.getFollow("/embed/m/")
			}
			want := r.want[mode]
			if want == "200" {
				if rec.Code != 200 || rec.Body.String() != "ok" {
					t.Errorf("%s/%s: %d", mode, r.name, rec.Code)
				}
			} else if rec.Code != 302 || rec.Header().Get("Location") != want || rec.Body.Len() != 0 {
				t.Errorf("%s/%s: %d loc=%q, want %q", mode, r.name, rec.Code, rec.Header().Get("Location"), want)
			}
			// The framed and full shells answer exactly like /embed/.
			for _, sp := range []string{"/page/m", "/full/m"} {
				var sr *httptest.ResponseRecorder
				if c := r.cookie(cur); c != nil {
					sr = e.get(sp, c)
				} else {
					sr = e.get(sp)
				}
				if sr.Code != rec.Code || sr.Header().Get("Location") != rec.Header().Get("Location") {
					t.Errorf("%s/%s %s: %d loc=%q, embed %d loc=%q", mode, r.name, sp, sr.Code, sr.Header().Get("Location"), rec.Code, rec.Header().Get("Location"))
				}
			}
		}
	}

	// Epoch bump invalidates an earlier valid grant.
	e.setMode(p.ID, db.ShareLink, "")
	cur, _ := e.db.GetPageByID(context.Background(), p.ID)
	g := e.grant(cur, auth.GrantLink, cur.ShareEpoch)
	if e.getFollow("/embed/m/", g).Code != 200 {
		t.Fatal("fresh grant rejected")
	}
	e.setMode(p.ID, db.ShareLink, "")
	if rec := e.get("/embed/m/", g); rec.Code != 302 {
		t.Errorf("grant survived epoch bump: %d", rec.Code)
	}
	// Version paths use the same grant check.
	if rec := e.get("/embed/m@1/"); rec.Code != 302 {
		t.Errorf("version path open: %d", rec.Code)
	}
}

func TestNoOracle(t *testing.T) {
	e := newEnv(t, nil)
	e.seed("exists", db.SharePrivate, map[string]string{"index.html": "x"})
	tr := e.seed("trashed", db.SharePrivate, map[string]string{"index.html": "x"})
	_ = e.db.TrashPage(context.Background(), tr.ID, db.TrashManual)
	a, b, c := e.get("/embed/exists/"), e.get("/embed/trashed/"), e.get("/embed/unknown/")
	for _, rec := range []*httptest.ResponseRecorder{a, b, c} {
		if rec.Code != 302 || rec.Body.Len() != 0 {
			t.Fatalf("%d %q", rec.Code, rec.Body.String())
		}
	}
	// Same shape for every slug: only the page's own id in `next`.
	if a.Header().Get("Location") != "/login?next=/page/exists" || c.Header().Get("Location") != "/login?next=/page/unknown" {
		t.Errorf("%q %q", a.Header().Get("Location"), c.Header().Get("Location"))
	}
	// Version of a private page: same redirect whether or not it exists.
	if x, y := e.get("/embed/exists@1/"), e.get("/embed/exists@9/"); x.Header().Get("Location") != "/login?next=/page/exists" || y.Header().Get("Location") != x.Header().Get("Location") {
		t.Errorf("version oracle: %q %q", x.Header().Get("Location"), y.Header().Get("Location"))
	}
}

func TestSecretLink(t *testing.T) {
	e := newEnv(t, nil)
	p := e.seed("lnk", db.ShareLink, map[string]string{"index.html": "secret page"})
	secret := auth.LinkSecret(secretKey, auth.PageKey(p.Slug, p.ID, p.CreatedAt), p.ShareEpoch)
	// A re-created page (different id) under the same slug rejects the old secret.
	if auth.LinkSecret(secretKey, auth.PageKey(p.Slug, p.ID+1, p.CreatedAt), p.ShareEpoch) == secret {
		t.Error("secret not bound to page id")
	}

	rec := e.get("/_pa/s/lnk/" + secret)
	if rec.Code != 302 || rec.Header().Get("Location") != "/page/lnk" {
		t.Fatalf("%d %v", rec.Code, rec.Header())
	}
	var gc *http.Cookie
	for _, c := range rec.Result().Cookies() {
		gc = c
	}
	if gc == nil || gc.Name != "__Host-pa_g_lnk" || !gc.HttpOnly || !gc.Secure || gc.Path != "/" || gc.SameSite != http.SameSiteLaxMode {
		t.Fatalf("cookie %+v", gc)
	}
	if rec := e.getFollow("/embed/lnk/", gc); rec.Code != 200 || rec.Header().Get("Set-Cookie") != "" {
		t.Errorf("with grant: %d", rec.Code)
	}

	for _, path := range []string{"/_pa/s/lnk/wrong", "/_pa/s/nope/" + secret, "/_pa/s/Bad_Id/x"} {
		rec := e.get(path)
		if rec.Code != 302 || !strings.HasPrefix(rec.Header().Get("Location"), "/login") || len(rec.Result().Cookies()) != 0 {
			t.Errorf("%s: %d %v", path, rec.Code, rec.Header())
		}
	}
	// Rotated secret: old one fails.
	e.setMode(p.ID, db.ShareLink, "")
	if rec := e.get("/_pa/s/lnk/" + secret); rec.Header().Get("Location") == "/page/lnk" {
		t.Error("old secret still works")
	}
	// Not link mode: same as wrong secret.
	e.setMode(p.ID, db.SharePublic, "")
	cur, _ := e.db.GetPageByID(context.Background(), p.ID)
	if rec := e.get("/_pa/s/lnk/" + auth.LinkSecret(secretKey, auth.PageKey(cur.Slug, cur.ID, cur.CreatedAt), cur.ShareEpoch)); rec.Header().Get("Location") == "/page/lnk" {
		t.Error("secret accepted in public mode")
	}
}

func TestPasswordLogin(t *testing.T) {
	e := newEnv(t, nil)
	hash, _ := auth.HashPassword("page-pw")
	p := e.seed("pw", db.SharePassword, map[string]string{"index.html": "x"})
	e.setMode(p.ID, db.SharePassword, hash)

	rec := e.get("/_pa/login/pw")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `action="/_pa/login/pw"`) ||
		rec.Header().Get("Content-Security-Policy") != "default-src 'none'; style-src 'self'; form-action 'self'; frame-ancestors 'none'" {
		t.Fatalf("form: %d %v", rec.Code, rec.Header())
	}
	post := func(pw string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("POST", "/_pa/login/pw", strings.NewReader(url.Values{"password": {pw}}.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.RemoteAddr = "203.0.113.5:1234"
		e.h.ServeHTTP(rec, req)
		return rec
	}
	if rec := post("wrong"); rec.Code != 401 || len(rec.Result().Cookies()) != 0 {
		t.Errorf("wrong: %d", rec.Code)
	}
	ok := post("page-pw")
	if ok.Code != 302 || ok.Header().Get("Location") != "/page/pw" || len(ok.Result().Cookies()) != 1 {
		t.Fatalf("good: %d %v", ok.Code, ok.Header())
	}
	if e.getFollow("/embed/pw/", ok.Result().Cookies()[0]).Code != 200 {
		t.Error("grant from password login rejected")
	}

	// Non-password page: form route answers like private.
	e.seed("other", db.SharePublic, map[string]string{"index.html": "x"})
	if rec := e.get("/_pa/login/other"); rec.Code != 302 || rec.Header().Get("Location") != "/login?next=/page/other" {
		t.Errorf("non-password: %d %v", rec.Code, rec.Header())
	}

	// Rate limit: 10 failures, then 429 even with the right password.
	for i := 0; i < 10; i++ {
		post("bad")
	}
	if rec := post("page-pw"); rec.Code != 429 {
		t.Errorf("limiter: %d", rec.Code)
	}
}

func TestLastViewedThrottle(t *testing.T) {
	e := newEnv(t, nil)
	p := e.seed("v", db.SharePublic, map[string]string{"index.html": "x"})
	viewed := func() int64 {
		cur, _ := e.db.GetPageByID(context.Background(), p.ID)
		if cur.LastViewedAt == nil {
			return 0
		}
		return *cur.LastViewedAt
	}
	e.get("/embed/nope/") // no 200: no write
	if viewed() != 0 {
		t.Fatal("written early")
	}
	t0 := e.now
	e.get("/embed/v/")
	if viewed() != t0.Unix() {
		t.Fatalf("first view: %d", viewed())
	}
	e.now = t0.Add(30 * time.Minute)
	e.get("/embed/v/")
	if viewed() != t0.Unix() {
		t.Error("written again within the hour")
	}
	e.now = t0.Add(61 * time.Minute)
	e.get("/embed/v/")
	if viewed() != e.now.Unix() {
		t.Error("not written after the hour")
	}
}
