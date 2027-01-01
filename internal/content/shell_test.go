package content

import (
	"context"
	"strings"
	"testing"

	"github.com/ianwijma/personal-artifact/internal/db"
)

func TestShellGoneAndMissing(t *testing.T) {
	e := newEnv(t, nil)
	p := e.seed("gone", db.SharePublic, map[string]string{"index.html": "x"})
	if err := e.db.TrashPage(context.Background(), p.ID, db.TrashManual); err != nil {
		t.Fatal(err)
	}
	for _, sp := range []string{"/page/gone", "/full/gone"} {
		if rec := e.get(sp, e.owner); rec.Code != 410 {
			t.Errorf("%s owner trashed: %d", sp, rec.Code)
		}
		if rec := e.get(sp); rec.Code != 302 || rec.Header().Get("Location") != "/login?next=/page/gone" {
			t.Errorf("%s anon trashed: %d %q", sp, rec.Code, rec.Header().Get("Location"))
		}
		if rec := e.get(strings.Replace(sp, "gone", "nothing", 1), e.owner); rec.Code != 404 {
			t.Errorf("%s owner missing: %d", sp, rec.Code)
		}
	}
}

func TestShellActions(t *testing.T) {
	e := newEnv(t, nil)
	p := e.seed("x", db.SharePublic, map[string]string{"index.html": "x"})

	owner := e.get("/page/x", e.owner).Body.String()
	if !strings.Contains(owner, `id="act-share"`) || !strings.Contains(owner, `id="act-comments"`) {
		t.Errorf("owner shell lacks actions")
	}
	viewer := e.get("/page/x")
	if viewer.Code != 200 || strings.Contains(viewer.Body.String(), `id="act-share"`) || strings.Contains(viewer.Body.String(), `id="act-comments"`) {
		t.Errorf("viewer shell (comments off): %d", viewer.Code)
	}

	on := true
	if err := e.db.UpdatePage(context.Background(), p.ID, db.PagePatch{ViewerComments: &on}); err != nil {
		t.Fatal(err)
	}
	b := e.get("/page/x").Body.String()
	if !strings.Contains(b, `id="act-comments"`) || strings.Contains(b, `data-token=""`) || !strings.Contains(b, `data-token="`) {
		t.Errorf("viewer shell (comments on) lacks comments or token")
	}
	if !strings.Contains(e.get("/page/x", e.owner).Body.String(), `data-token=""`) {
		t.Errorf("owner got a viewer token")
	}
}

// D34-D36: phone markup. Same actions in the overflow menu as on the bar, a tappable version
// pill for the owner, the selection bar when comments are on, safe-area viewport.
func TestShellMobile(t *testing.T) {
	e := newEnv(t, nil)
	e.seed("x", db.SharePublic, map[string]string{"index.html": "x"})
	owner := e.get("/page/x", e.owner).Body.String()
	for _, want := range []string{
		`viewport-fit=cover`, `interactive-widget=resizes-content`,
		`id="menu-btn"`, `id="act-ver"`, `id="selbar"`,
		`data-do="act-embed"`, `data-do="act-share"`, `data-do="act-versions"`, `data-do="act-trash"`,
		`id="menu" class="menu"`, `id="act-comments"`,
	} {
		if !strings.Contains(owner, want) {
			t.Errorf("owner framed shell lacks %q", want)
		}
	}
	// Viewer without comments: menu has the common actions only, no owner actions, no selection bar.
	viewer := e.get("/page/x").Body.String()
	if !strings.Contains(viewer, `id="menu-btn"`) || strings.Contains(viewer, `data-do="act-share"`) ||
		strings.Contains(viewer, `id="selbar"`) || strings.Contains(viewer, `id="act-ver"`) {
		t.Errorf("viewer shell mobile markup")
	}
}

// D55: the logo on the left of the framed bar opens the overview, for the owner only.
// The overflow menu keeps its own Overview item.
func TestShellLogoLink(t *testing.T) {
	e := newEnv(t, nil)
	e.seed("x", db.SharePublic, map[string]string{"index.html": "x"})
	logo := `<img class="logo" src="` + ShellIconPath + `"`
	owner := e.get("/page/x", e.owner).Body.String()
	if !strings.Contains(owner, `id="act-overview" href="/" aria-label="Personal Artifacts, overview" title="Overview">`+logo) ||
		!strings.Contains(owner, `<span>Personal Artifacts</span></a>`) {
		t.Errorf("owner framed shell lacks the logo link")
	}
	if !strings.Contains(owner, `role="menuitem" href="/"`) {
		t.Errorf("overflow menu lacks Overview")
	}
	if strings.Contains(e.get("/page/x").Body.String(), logo) {
		t.Errorf("viewer got the logo link")
	}
}

// The iOS home screen takes a PNG only, linked as apple-touch-icon.
func TestShellTouchIcon(t *testing.T) {
	e := newEnv(t, nil)
	e.seed("x", db.SharePublic, map[string]string{"index.html": "x"})
	for _, p := range []string{"/page/x", "/full/x"} {
		if b := e.get(p).Body.String(); !strings.Contains(b, `<link rel="apple-touch-icon" href="`+ShellTouchIconPath+`">`) {
			t.Errorf("%s: no touch icon link", p)
		}
	}
	rec := e.get(ShellTouchIconPath)
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "image/png" || !strings.HasPrefix(rec.Body.String(), "\x89PNG") {
		t.Errorf("touch icon: %d %v", rec.Code, rec.Header())
	}
}

func TestShellFrameAndHeaders(t *testing.T) {
	e := newEnv(t, nil)
	p := e.seed("x", db.SharePublic, map[string]string{"index.html": "x", "about.html": "a"})
	v2, err := e.db.CreateVersion(context.Background(), db.Version{PageID: p.ID, Kind: "site", Entry: "index.html", ManifestHash: "x-m2"})
	if err != nil {
		t.Fatal(err)
	}
	cur := v2.Number
	if err := e.db.UpdatePage(context.Background(), p.ID, db.PagePatch{CurrentVersion: &cur}); err != nil {
		t.Fatal(err)
	}

	for path, want := range map[string]string{
		"/page/x?v=1":            `src="/embed/x@1/"`,
		"/page/x?v=zzz":          `src="/embed/x/?v=zzz"`,
		"/page/x@1":              `src="/embed/x@1/"`,
		"/page/x@1~2":            `src="/embed/x@1~2/"`,
		"/page/x/about.html":     `src="/embed/x/about.html"`,
		"/full/x/about.html":     `src="/embed/x/about.html"`,
		"/page/x/":               `src="/embed/x/"`,
		"/page/x?comments=1":     `data-open-comments="true"`,
		"/page/x?v=1&comments=1": `v1 of 2`,
	} {
		rec := e.get(path)
		if rec.Code != 200 || !strings.Contains(rec.Body.String(), want) {
			t.Errorf("%s: %d, want %q in body", path, rec.Code, want)
		}
	}

	rec := e.get("/page/x/?_pa=print")
	if rec.Code != 301 || rec.Header().Get("Location") != "/embed/x/?_pa=print" {
		t.Errorf("print redirect: %d %q", rec.Code, rec.Header().Get("Location"))
	}

	rec = e.get("/page/x")
	h := rec.Header()
	if h.Get("Set-Cookie") != "" || h.Get("Cache-Control") != "private, no-cache" || h.Get("Vary") != "Cookie" ||
		h.Get("X-Robots-Tag") != "noindex, nofollow" || len(h.Values("Content-Security-Policy")) != 0 {
		t.Errorf("shell headers: %v", h)
	}
}

func TestShellTitleOnlyAfterAccess(t *testing.T) {
	e := newEnv(t, nil)
	p := e.seed("secret-slug", db.SharePrivate, map[string]string{"index.html": "x"})
	title := "Very Secret Title"
	if err := e.db.UpdatePage(context.Background(), p.ID, db.PagePatch{Title: &title}); err != nil {
		t.Fatal(err)
	}
	rec := e.get("/page/secret-slug")
	if rec.Code != 302 || strings.Contains(rec.Body.String(), title) {
		t.Errorf("anon: %d %q", rec.Code, rec.Body.String())
	}
	rec = e.get("/page/secret-slug", e.owner)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "<title>"+title+"</title>") {
		t.Errorf("owner: %d", rec.Code)
	}
}
