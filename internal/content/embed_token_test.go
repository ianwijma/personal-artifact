package content

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ianwijma/personal-artifact/internal/auth"
	"github.com/ianwijma/personal-artifact/internal/config"
	"github.com/ianwijma/personal-artifact/internal/db"
	"github.com/ianwijma/personal-artifact/internal/runtime"
)

func tokEnv(t *testing.T) *env {
	return newEnv(t, func(c *config.Config) { c.Runtime, c.PageTokenTTL = true, 24*time.Hour })
}

// mint makes a path token.
func (e *env) mint(p db.Page, via string) string {
	return e.srv.signer.MintPath(runtime.PathClaims{PageID: p.ID, Created: p.CreatedAt, Epoch: p.ShareEpoch, Via: via}, e.now)
}

// pathTokenOf extracts the token of a tokenized path.
func pathTokenOf(loc string) string {
	return strings.SplitN(strings.TrimPrefix(loc, "/embed/~"), "/", 2)[0]
}

// pageTokenIn extracts the injected page token from an HTML body.
func pageTokenIn(body string) string {
	m := tokRe.FindStringSubmatch(body)
	if m == nil {
		return ""
	}
	return m[1]
}

// fetch makes a cookie-less request with optional headers.
func (e *env) fetch(path string, hdr map[string]string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", path, nil)
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	e.h.ServeHTTP(rec, req)
	return rec
}

// getFollow is get, then follows a redirect to a tokenized path without cookies.
func (e *env) getFollow(path string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	rec := e.get(path, cookies...)
	if loc := rec.Header().Get("Location"); rec.Code == 302 && strings.HasPrefix(loc, "/embed/~") {
		return e.fetch(loc, nil)
	}
	return rec
}

var docNav = map[string]string{"Sec-Fetch-Dest": "iframe"}

func TestCleanNonPublicHTMLRedirectsToToken(t *testing.T) {
	e := tokEnv(t)
	files := map[string]string{"index.html": "<head></head>hello", "app.js": "var a=1"}
	p := e.seed("m", db.SharePrivate, files)

	rec := e.get("/embed/m/?_pa=print", e.owner)
	loc := rec.Header().Get("Location")
	if rec.Code != 302 || !strings.HasPrefix(loc, "/embed/~") || !strings.HasSuffix(loc, "/m/?_pa=print") {
		t.Fatalf("owner clean html: %d %q", rec.Code, loc)
	}
	if rec.Header().Get("Set-Cookie") != "" {
		t.Error("cookie set")
	}
	// The tokenized path serves the page with no cookie at all.
	body := e.fetch(loc, nil)
	if body.Code != 200 || !strings.Contains(body.Body.String(), "hello") {
		t.Fatalf("tokenized html: %d", body.Code)
	}
	if got := body.Header().Get("Cache-Control"); got != "private, no-cache" {
		t.Errorf("html cache-control %q", got)
	}
	if body.Header().Get("Referrer-Policy") != "no-referrer" || body.Header().Get("Set-Cookie") != "" {
		t.Errorf("headers: %v", body.Header())
	}
	// Cookie-less fetch: the injected page token is never the owner kind.
	pt := pageTokenIn(body.Body.String())
	if pt == "" {
		t.Fatal("no runtime tag")
	}
	if c, err := e.srv.signer.Parse(pt, e.now); err != nil || c.Kind == runtime.KindOwner {
		t.Errorf("cookie-less page token: %+v %v", c, err)
	}
	// With the owner cookie it is.
	withCookie := e.get(loc, e.owner)
	if c, err := e.srv.signer.Parse(pageTokenIn(withCookie.Body.String()), e.now); err != nil || c.Kind != runtime.KindOwner {
		t.Errorf("owner-cookie page token: %+v %v", c, err)
	}
	if c, _, err := e.srv.signer.VerifyPath(t.Context(), e.db, pathTokenOf(loc), e.now); err != nil || c.Via != runtime.ViaOwner {
		t.Errorf("redirect path token: %+v %v", c, err)
	}

	// Asset via the tokenized path, no cookie.
	base := loc[:strings.Index(loc, "/m/")]
	asset := e.fetch(base+"/m/app.js", nil)
	if asset.Code != 200 || asset.Body.String() != "var a=1" {
		t.Fatalf("asset: %d", asset.Code)
	}
	if cc := asset.Header().Get("Cache-Control"); !strings.Contains(cc, "private") || strings.Contains(cc, "public") {
		t.Errorf("asset cache-control %q", cc)
	}
	if asset.Header().Get("Set-Cookie") != "" || asset.Header().Get("Referrer-Policy") != "no-referrer" {
		t.Error("asset headers")
	}
	// Version path of the same page is covered by the token.
	if rec := e.fetch(base+"/m@1/app.js", nil); rec.Code != 200 {
		t.Errorf("version asset: %d", rec.Code)
	}
	// A non-HTML file on the clean path is served directly (cookie check).
	if rec := e.get("/embed/m/app.js", e.owner); rec.Code != 200 || rec.Body.String() != "var a=1" {
		t.Errorf("clean asset: %d", rec.Code)
	}
	if rec := e.get("/embed/m/app.js"); rec.Code != 302 || rec.Header().Get("Location") != "/login?next=/page/m" {
		t.Errorf("clean asset anon: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	// A bare dir path keeps the token on the slash redirect.
	if rec := e.fetch(base+"/m", nil); rec.Code != 302 || rec.Header().Get("Location") != base+"/m/" {
		t.Errorf("slash redirect: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	_ = p
}

func TestLinkAndPasswordViewerRedirectKinds(t *testing.T) {
	e := tokEnv(t)
	pw, _ := auth.HashPassword("x")
	p := e.seed("m", db.ShareLink, map[string]string{"index.html": "<head></head>hi"})
	rec := e.get("/embed/m/", e.grant(p, auth.GrantLink, p.ShareEpoch))
	if rec.Code != 302 || !strings.HasPrefix(rec.Header().Get("Location"), "/embed/~") {
		t.Fatalf("link viewer: %d", rec.Code)
	}
	tok := pathTokenOf(rec.Header().Get("Location"))
	if c, _, err := e.srv.signer.VerifyPath(t.Context(), e.db, tok, e.now); err != nil || c.Via != runtime.ViaLink {
		t.Errorf("link token: %+v %v", c, err)
	}
	if pt := pageTokenIn(e.fetch(rec.Header().Get("Location"), nil).Body.String()); pt == "" {
		t.Error("no page token")
	} else if c, err := e.srv.signer.Parse(pt, e.now); err != nil || c.Kind != runtime.KindLink {
		t.Errorf("link page token: %+v %v", c, err)
	}
	e.setMode(p.ID, db.SharePassword, pw)
	cur, _ := e.db.GetPageByID(context.Background(), p.ID)
	rec = e.get("/embed/m/", e.grant(cur, auth.GrantPassword, cur.ShareEpoch))
	tok = pathTokenOf(rec.Header().Get("Location"))
	if c, _, err := e.srv.signer.VerifyPath(t.Context(), e.db, tok, e.now); err != nil || c.Via != runtime.ViaPassword {
		t.Errorf("password token: %+v %v", c, err)
	}
	// The link token no longer works once the mode is password.
	if rec := e.fetch("/embed/~"+e.mint(cur, runtime.ViaLink)+"/m/", nil); rec.Code != 403 {
		t.Errorf("link via on password page: %d", rec.Code)
	}
	if e.fetch(rec.Header().Get("Location"), nil).Code != 200 {
		t.Error("password tokenized path rejected")
	}
}

func TestPublicHTMLNoRedirect(t *testing.T) {
	e := tokEnv(t)
	e.seed("m", db.SharePublic, map[string]string{"index.html": "<head></head>pub"})
	for _, c := range []*http.Cookie{nil, e.owner} {
		var rec *httptest.ResponseRecorder
		if c == nil {
			rec = e.get("/embed/m/")
		} else {
			rec = e.get("/embed/m/", c)
		}
		if rec.Code != 200 || !strings.Contains(rec.Body.String(), "pub") {
			t.Errorf("public: %d", rec.Code)
		}
	}
	if cc := e.get("/embed/m/").Header().Get("Cache-Control"); cc != "public, no-cache" {
		t.Errorf("public cache-control %q", cc)
	}
}

func TestTokenRejections(t *testing.T) {
	e := tokEnv(t)
	files := map[string]string{"index.html": "<head></head>x", "app.js": "js"}
	a := e.seed("a", db.SharePrivate, files)
	b := e.seed("b", db.SharePrivate, files)
	tokA := e.mint(a, runtime.ViaOwner)

	reject := func(name, path string) {
		t.Helper()
		if rec := e.fetch(path, nil); rec.Code != 403 {
			t.Errorf("%s: asset got %d, want 403", name, rec.Code)
		}
		// A frame gets the small 401 page: a login redirect cannot render there.
		rec := e.fetch(path, docNav)
		if rec.Code != 401 || !strings.Contains(rec.Body.String(), "This view has expired") || rec.Header().Get("Location") != "" {
			t.Errorf("%s: frame got %d %q", name, rec.Code, rec.Body.String())
		}
		// A top-level document goes to the clean URL.
		rec = e.fetch(path, map[string]string{"Sec-Fetch-Dest": "document"})
		want := "/embed/" + path[strings.Index(path[len("/embed/~"):], "/")+len("/embed/~")+1:]
		if rec.Code != 302 || rec.Header().Get("Location") != want {
			t.Errorf("%s: document got %d %q, want 302 %q", name, rec.Code, rec.Header().Get("Location"), want)
		}
	}
	if rec := e.fetch("/embed/~"+tokA+"/a/app.js", nil); rec.Code != 200 {
		t.Fatalf("good token: %d", rec.Code)
	}
	reject("wrong page", "/embed/~"+tokA+"/b/app.js")
	reject("bad signature", "/embed/~"+tokA[:len(tokA)-2]+"xx/a/app.js")
	reject("garbage", "/embed/~nope/a/app.js")

	// Wrong kind for the page's mode.
	reject("link token on private page", "/embed/~"+e.mint(a, runtime.ViaLink)+"/a/app.js")

	// Expired token.
	e.now = e.now.Add(25 * time.Hour)
	reject("expired token", "/embed/~"+tokA+"/a/app.js")
	e.now = e.now.Add(-25 * time.Hour)

	// Epoch bump (a share change).
	e.setMode(a.ID, db.SharePrivate, "")
	reject("epoch bump", "/embed/~"+tokA+"/a/app.js")

	// Trashed.
	tokB := e.mint(b, runtime.ViaOwner)
	if e.fetch("/embed/~"+tokB+"/b/app.js", nil).Code != 200 {
		t.Fatal("b token rejected before trash")
	}
	if err := e.db.TrashPage(context.Background(), b.ID, db.TrashManual); err != nil {
		t.Fatal(err)
	}
	reject("trashed", "/embed/~"+tokB+"/b/app.js")

	// Expired share link.
	c := e.seed("c", db.ShareLink, files)
	exp := e.now.Add(time.Hour).Unix()
	if err := e.db.UpdatePage(context.Background(), c.ID, db.PagePatch{ShareExpiresAt: &exp}); err != nil {
		t.Fatal(err)
	}
	c, _ = e.db.GetPageByID(context.Background(), c.ID)
	tokC := e.mint(c, runtime.ViaLink)
	if e.fetch("/embed/~"+tokC+"/c/app.js", nil).Code != 200 {
		t.Fatal("link token rejected before expiry")
	}
	e.now = e.now.Add(2 * time.Hour)
	reject("expired link", "/embed/~"+tokC+"/c/app.js")
	// Cookies never help on a tokenized path.
	if rec := e.get("/embed/~nope/a/app.js", e.owner); rec.Code != 403 {
		t.Errorf("owner cookie on bad token: %d", rec.Code)
	}
}

func TestShellFrameCarriesToken(t *testing.T) {
	e := tokEnv(t)
	e.seed("m", db.SharePrivate, map[string]string{"index.html": "<head></head>x"})
	for _, sp := range []string{"/page/m", "/full/m"} {
		rec := e.get(sp, e.owner)
		body := rec.Body.String()
		i := strings.Index(body, `src="/embed/~`)
		if rec.Code != 200 || i < 0 || !strings.Contains(body, `/m/"`) || !strings.Contains(body, `data-frame-token="`) || strings.Contains(body, `data-frame-token=""`) {
			t.Errorf("%s frame src: %d", sp, rec.Code)
		}
	}
	// Copy embed link stays the clean URL.
	if b := e.get("/page/m", e.owner).Body.String(); !strings.Contains(b, `data-embed-url="https://pa.example/embed/m/"`) {
		t.Error("embed url not clean")
	}
	// Public pages keep the clean frame src.
	e.seed("pub", db.SharePublic, map[string]string{"index.html": "x"})
	if b := e.get("/page/pub").Body.String(); !strings.Contains(b, `src="/embed/pub/"`) || !strings.Contains(b, `data-frame-token=""`) {
		t.Error("public frame src")
	}
}

// The path token and the page token are different tokens: neither verifies as the other.
func TestPathTokenAndPageTokenAreSeparate(t *testing.T) {
	e := tokEnv(t)
	files := map[string]string{"index.html": "<head></head>x", "app.js": "js"}
	p := e.seed("a", db.SharePrivate, files)
	pathTok := e.mint(p, runtime.ViaOwner)
	pageTok := e.pageToken(p, runtime.KindOwner)

	// A path token is no page token: every runtime endpoint rejects it.
	if _, err := e.srv.signer.Parse(pathTok, e.now); err == nil {
		t.Error("path token parsed as a page token")
	}
	if rec, _ := e.data("PUT", "a/x", pathTok, `1`); rec.Code != 401 {
		t.Errorf("data with path token: %d", rec.Code)
	}
	if rec, _ := e.data("GET", "a/x", pathTok, ``); rec.Code != 401 {
		t.Errorf("data read with path token: %d", rec.Code)
	}
	for _, u := range []string{"/_pa/proxy/a/gh/x", "/_pa/comments/a"} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("GET", u, nil)
		req.Header.Set("Authorization", "PA-Page "+pathTok)
		e.h.ServeHTTP(rec, req)
		if rec.Code != 401 {
			t.Errorf("%s with path token: %d", u, rec.Code)
		}
	}
	// A page token is no path token: it opens nothing under /embed/~.
	if _, _, err := e.srv.signer.VerifyPath(t.Context(), e.db, pageTok, e.now); err == nil {
		t.Error("page token verified as a path token")
	}
	if rec := e.fetch("/embed/~"+pageTok+"/a/app.js", nil); rec.Code != 403 {
		t.Errorf("page token in path: %d", rec.Code)
	}
	if rec := e.fetch("/embed/~"+pathTok+"/a/app.js", nil); rec.Code != 200 {
		t.Errorf("path token in path: %d", rec.Code)
	}
}

// The proxy needs the owner kind: a tokenized page fetched without the owner
// cookie never gets it.
func TestTokenizedPageProxyNeedsOwnerCookie(t *testing.T) {
	e := tokEnv(t)
	e.seed("a", db.SharePrivate, map[string]string{"index.html": "<head></head>x"})
	loc := e.get("/embed/a/", e.owner).Header().Get("Location")
	proxy := func(body string) int {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("GET", "/_pa/proxy/a/gh/x", nil)
		req.Header.Set("Authorization", "PA-Page "+pageTokenIn(body))
		e.h.ServeHTTP(rec, req)
		return rec.Code
	}
	if code := proxy(e.fetch(loc, docNav).Body.String()); code != 403 {
		t.Errorf("cookie-less tokenized page, proxy: %d", code)
	}
	if code := proxy(e.get(loc, e.owner).Body.String()); code != 404 { // owner gate passed, no such secret
		t.Errorf("owner cookie, proxy: %d", code)
	}
}

func TestPathTokenViaRechecked(t *testing.T) {
	e := tokEnv(t)
	files := map[string]string{"index.html": "<head></head>x", "app.js": "js"}
	p := e.seed("a", db.SharePrivate, files)
	tok := e.mint(p, runtime.ViaOwner)
	if e.fetch("/embed/~"+tok+"/a/app.js", nil).Code != 200 {
		t.Fatal("owner via rejected")
	}
	// A link via dies when the page is not (or no longer) in link mode.
	if e.fetch("/embed/~"+e.mint(p, runtime.ViaLink)+"/a/app.js", nil).Code != 403 {
		t.Error("link via on private page")
	}
	if e.fetch("/embed/~"+e.mint(p, runtime.ViaPassword)+"/a/app.js", nil).Code != 403 {
		t.Error("password via on private page")
	}
	if e.fetch("/embed/~"+e.mint(p, "bogus")+"/a/app.js", nil).Code != 403 {
		t.Error("unknown via")
	}
}

func TestFrameWithoutAccessGets401(t *testing.T) {
	e := tokEnv(t)
	e.seed("priv", db.SharePrivate, map[string]string{"index.html": "<head></head>x"})
	gone := e.seed("gone", db.SharePrivate, map[string]string{"index.html": "<head></head>x"})
	if err := e.db.TrashPage(context.Background(), gone.ID, db.TrashManual); err != nil {
		t.Fatal(err)
	}
	var first string
	for _, path := range []string{"/embed/priv/", "/embed/gone/", "/embed/nothing/"} {
		rec := e.fetch(path, docNav)
		if rec.Code != 401 || !strings.Contains(rec.Body.String(), "Reload the page") || rec.Header().Get("Location") != "" {
			t.Errorf("%s frame: %d", path, rec.Code)
		}
		if first == "" {
			first = rec.Body.String()
		} else if rec.Body.String() != first {
			t.Errorf("%s: body differs (existence oracle)", path)
		}
		// Top level keeps the login redirect.
		if rec := e.fetch(path, map[string]string{"Sec-Fetch-Dest": "document"}); rec.Code != 302 {
			t.Errorf("%s top-level: %d", path, rec.Code)
		}
	}
	// The owner's cookie still works for the same frame request.
	if rec := e.get("/embed/priv/", e.owner); rec.Code != 302 {
		t.Errorf("owner: %d", rec.Code)
	}
}

func TestShellKeepsDeepLinkQuery(t *testing.T) {
	e := tokEnv(t)
	e.seed("m", db.SharePrivate, map[string]string{"index.html": "x", "sub/file.html": "y"})
	b := e.get("/page/m/sub/file.html?x=1&v=1&y=a%20b", e.owner).Body.String()
	if !strings.Contains(b, `/m@1/sub/file.html?x=1&amp;y=a%20b"`) || strings.Contains(b, "v=1&") {
		t.Errorf("frame query: %s", b[strings.Index(b, "<iframe"):])
	}
	b = e.get("/page/m/sub/file.html?x=1", e.owner).Body.String()
	if !strings.Contains(b, `/m/sub/file.html?x=1"`) {
		t.Errorf("frame query (no v): %s", b[strings.Index(b, "<iframe"):])
	}
}
