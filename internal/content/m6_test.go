package content

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"

	"github.com/ianwijma/personal-artifact/internal/blob"
	"github.com/ianwijma/personal-artifact/internal/db"
	"github.com/ianwijma/personal-artifact/internal/diff"
	"github.com/ianwijma/personal-artifact/internal/runtime"
)

// addVersion adds a version with the given files and makes it current.
func (e *env) addVersion(p db.Page, n string, files map[string]string) {
	e.t.Helper()
	ctx := context.Background()
	v, err := e.db.CreateVersion(ctx, db.Version{PageID: p.ID, Kind: "site", Entry: "index.html", ManifestHash: p.Slug + "-" + n})
	e.e2(err)
	var vfs []db.VersionFile
	for path, body := range files {
		sum := sha256.Sum256([]byte(body))
		sha := hex.EncodeToString(sum[:])
		e.e2(e.blob.Put(ctx, blob.BlobKey(sha), strings.NewReader(body), int64(len(body)), ""))
		vfs = append(vfs, db.VersionFile{Path: path, BlobSHA256: sha, Size: int64(len(body)), ContentType: "text/html", Role: "source"})
	}
	e.e2(e.db.InsertVersionFiles(ctx, v.ID, vfs))
	cur := v.Number
	e.e2(e.db.UpdatePage(ctx, p.ID, db.PagePatch{CurrentVersion: &cur}))
}

func (e *env) e2(err error) {
	e.t.Helper()
	if err != nil {
		e.t.Fatal(err)
	}
}

func TestCompareView(t *testing.T) {
	e := runtimeEnv(t)
	p := e.seed("cmp", "private", map[string]string{
		"index.html": "<html><head></head><body><p>one two three</p></body></html>",
	})
	e.addVersion(p, "2", map[string]string{
		"index.html": "<html><head></head><body><p>one two new three</p></body></html>",
	})

	// Same access rules as version paths: anonymous gets the login redirect.
	if rec := e.get("/embed/cmp@1~2/"); rec.Code != 302 {
		t.Fatalf("anonymous: %d", rec.Code)
	}
	rec := e.getFollow("/embed/cmp@1~2/", e.owner)
	body := rec.Body.String()
	if rec.Code != 200 || !strings.Contains(body, `<ins class="pa-add">new</ins>`) {
		t.Fatalf("compare: %d %q", rec.Code, body)
	}
	for _, want := range []string{diff.CSSPath, diff.JSPath, `data-pa-a="1"`, `data-pa-b="2"`, `data-pa-added="1"`, `data-pa-removed="0"`, `data-pa-current="false"`, runtime.AssetPath} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q in %q", want, body)
		}
	}
	if rec.Header().Get("Cache-Control") != "private, no-cache" {
		t.Errorf("html cache header: %q", rec.Header().Get("Cache-Control"))
	}
	// Unknown version, bad syntax.
	if c := e.get("/embed/cmp@1~9/", e.owner).Code; c != 404 {
		t.Errorf("unknown b: %d", c)
	}
	if c := e.get("/embed/cmp@1~x/", e.owner).Code; c != 404 {
		t.Errorf("bad b: %d", c)
	}
	// Assets are served.
	for _, a := range []string{diff.CSSPath, diff.JSPath} {
		if r := e.get(a); r.Code != 200 || r.Body.Len() == 0 {
			t.Errorf("%s: %d", a, r.Code)
		}
	}
	// A plain version path is not marked.
	if strings.Contains(e.get("/embed/cmp@2/", e.owner).Body.String(), "pa-add") {
		t.Error("version path was marked")
	}
}

func TestPrintView(t *testing.T) {
	// Print works with the runtime off.
	e := newEnv(t, nil)
	e.seed("prt", "public", map[string]string{"index.html": "<html><head></head><body>hi</body></html>", "app.js": "x"})
	body := e.get("/embed/prt/?_pa=print").Body.String()
	if !strings.Contains(body, runtime.PrintJSPath) || !strings.Contains(body, runtime.PrintCSSPath) || strings.Contains(body, runtime.AssetPath) {
		t.Errorf("print tags: %q", body)
	}
	if strings.Contains(e.get("/embed/prt/").Body.String(), "print-") {
		t.Error("print tag without ?_pa=print")
	}
	if !strings.Contains(e.get("/embed/prt@1/?_pa=print").Body.String(), runtime.PrintJSPath) {
		t.Error("print on a version path")
	}
	if e.get("/embed/prt/app.js?_pa=print").Body.String() != "x" {
		t.Error("non-HTML changed")
	}
	for _, a := range []string{runtime.PrintJSPath, runtime.PrintCSSPath} {
		if r := e.get(a); r.Code != 200 || r.Body.Len() == 0 {
			t.Errorf("%s: %d", a, r.Code)
		}
	}
	// The print JS prints once; the runtime skips its UI in print mode.
	js := string(runtime.PrintJS())
	if strings.Count(js, "window.print()") != 1 || !strings.Contains(js, "document.fonts") || !strings.Contains(js, "mermaid") {
		t.Error("print.js does not wait for fonts and mermaid, or prints more than once")
	}
	for _, want := range []string{"document.images", "MutationObserver", "requestAnimationFrame", "HARD_CAP", "marquee"} {
		if !strings.Contains(js, want) {
			t.Errorf("print.js settle wait is missing %q", want)
		}
	}
	css := string(runtime.PrintCSS())
	if !strings.Contains(css, "animation: none") || strings.Contains(css, "table, ") || strings.Contains(css, "tr {") {
		t.Error("print.css must neutralise animations and must not forbid breaks inside tables or rows")
	}
	if !strings.Contains(string(runtime.JS()), "_pa=print") {
		t.Error("runtime.js has no print mode check")
	}
}
