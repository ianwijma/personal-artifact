package content

import (
	"context"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/ianwijma/personal-artifact/internal/config"
	"github.com/ianwijma/personal-artifact/internal/db"
	"github.com/ianwijma/personal-artifact/internal/stats"
)

func TestViewCounting(t *testing.T) {
	e := newEnv(t, func(c *config.Config) { c.Runtime = true })
	counter := stats.New(e.db, nil, func() time.Time { return e.now })
	e.srv.deps.Stats = counter
	p := e.seed("pub", db.SharePublic, map[string]string{
		"index.html": "<head></head>", "app.js": "var a=1;",
	})

	e.get("/embed/pub/")             // counts
	e.get("/embed/pub/", e.owner)    // owner visits count (D25)
	e.get("/embed/pub/app.js")       // asset: no
	e.do("HEAD", "/embed/pub/")      // HEAD: no
	e.get("/embed/pub/missing.html") // 404: no
	e.get("/embed/pub@1/")           // version path HTML counts
	if err := counter.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	got, _ := e.db.GetPageByID(context.Background(), p.ID)
	if got.ViewsTotal != 3 {
		t.Errorf("views_total = %d, want 3", got.ViewsTotal)
	}
}

// A gallery card preview (?_pa=preview) is not a visit (D37, D25): no view and
// no last_viewed_at.
func TestPreviewNotCounted(t *testing.T) {
	e := newEnv(t, func(c *config.Config) { c.Runtime = true })
	counter := stats.New(e.db, nil, func() time.Time { return e.now })
	e.srv.deps.Stats = counter
	p := e.seed("pub", db.SharePublic, map[string]string{"index.html": "<head></head>"})

	if r := e.get("/embed/pub/?_pa=preview", e.owner); r.Code != 200 {
		t.Fatalf("preview status = %d, want 200", r.Code)
	}
	if err := counter.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	got, _ := e.db.GetPageByID(context.Background(), p.ID)
	if got.ViewsTotal != 0 {
		t.Errorf("views_total = %d, want 0", got.ViewsTotal)
	}
	if got.LastViewedAt != nil {
		t.Errorf("last_viewed_at = %d, want unset", *got.LastViewedAt)
	}
}

// Sub-files (CSS, images) never set last_viewed_at; only the HTML document
// does. A preview response must not set Referrer-Policy: unsafe-url.
func TestPreviewSubFilesNotCounted(t *testing.T) {
	e := newEnv(t, func(c *config.Config) { c.Runtime = true })
	p := e.seed("pub", db.SharePublic, map[string]string{
		"index.html": `<head><link rel="stylesheet" href="style.css"></head>`, "style.css": "body{}",
	})
	rec := httptest.NewRecorder()
	page := httptest.NewRequest("GET", "/embed/pub/?_pa=preview", nil)
	page.AddCookie(e.owner)
	e.h.ServeHTTP(rec, page)
	if rec.Header().Get("Referrer-Policy") == "unsafe-url" {
		t.Error("preview must not send Referrer-Policy: unsafe-url")
	}
	rec = httptest.NewRecorder()
	css := httptest.NewRequest("GET", "/embed/pub/style.css", nil)
	css.AddCookie(e.owner)
	e.h.ServeHTTP(rec, css)
	if rec.Code != 200 {
		t.Fatalf("style.css status = %d, want 200", rec.Code)
	}
	got, _ := e.db.GetPageByID(context.Background(), p.ID)
	if got.LastViewedAt != nil {
		t.Errorf("last_viewed_at = %d after preview sub-file, want unset", *got.LastViewedAt)
	}
	// A plain sub-file load is no visit either; the HTML document is.
	rec = httptest.NewRecorder()
	e.h.ServeHTTP(rec, httptest.NewRequest("GET", "/embed/pub/", nil))
	got, _ = e.db.GetPageByID(context.Background(), p.ID)
	if got.LastViewedAt == nil {
		t.Error("HTML document load should set last_viewed_at")
	}
}
