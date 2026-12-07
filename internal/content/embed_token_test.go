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

func (e *env) mint(p db.Page, kind string) string {
	return e.srv.signer.Mint(runtime.Claims{PageID: p.ID, Created: p.CreatedAt, Version: 1, Epoch: p.ShareEpoch, Kind: kind}, e.now)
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
	// The injected runtime token keeps the owner kind.
	if !strings.Contains(body.Body.String(), `data-pa-token="`) {
		t.Fatal("no runtime tag")
	}
	tokPath := strings.TrimPrefix(loc, "/embed/~")
	tok := tokPath[:strings.Index(tokPath, "/")]
	if c, err := e.srv.signer.Parse(tok, e.now); err != nil || c.Kind != runtime.KindOwner {
		t.Errorf("redirect token: %+v %v", c, err)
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
	tok := strings.SplitN(strings.TrimPrefix(rec.Header().Get("Location"), "/embed/~"), "/", 2)[0]
	if c, err := e.srv.signer.Parse(tok, e.now); err != nil || c.Kind != runtime.KindLink {
		t.Errorf("link token: %+v %v", c, err)
	}
	e.setMode(p.ID, db.SharePassword, pw)
	cur, _ := e.db.GetPageByID(context.Background(), p.ID)
	rec = e.get("/embed/m/", e.grant(cur, auth.GrantPassword, cur.ShareEpoch))
	tok = strings.SplitN(strings.TrimPrefix(rec.Header().Get("Location"), "/embed/~"), "/", 2)[0]
	if c, err := e.srv.signer.Parse(tok, e.now); err != nil || c.Kind != runtime.KindPassword {
		t.Errorf("password token: %+v %v", c, err)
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
	tokA := e.mint(a, runtime.KindOwner)

	reject := func(name, path string) {
		t.Helper()
		if rec := e.fetch(path, nil); rec.Code != 403 {
			t.Errorf("%s: asset got %d, want 403", name, rec.Code)
		}
		rec := e.fetch(path, docNav)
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
	reject("link token on private page", "/embed/~"+e.mint(a, runtime.KindLink)+"/a/app.js")

	// Expired token.
	e.now = e.now.Add(25 * time.Hour)
	reject("expired token", "/embed/~"+tokA+"/a/app.js")
	e.now = e.now.Add(-25 * time.Hour)

	// Epoch bump (a share change).
	e.setMode(a.ID, db.SharePrivate, "")
	reject("epoch bump", "/embed/~"+tokA+"/a/app.js")

	// Trashed.
	tokB := e.mint(b, runtime.KindOwner)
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
	tokC := e.mint(c, runtime.KindLink)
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
