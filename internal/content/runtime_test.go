package content

import (
	"context"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/ianwijma/personal-artifact/internal/config"
	"github.com/ianwijma/personal-artifact/internal/db"
	"github.com/ianwijma/personal-artifact/internal/runtime"
)

func runtimeEnv(t *testing.T) *env {
	return newEnv(t, func(c *config.Config) {
		c.Runtime, c.PageTokenTTL = true, time.Hour
	})
}

var tokRe = regexp.MustCompile(`data-pa-token="([^"]+)"`)

func TestRuntimeInjection(t *testing.T) {
	e := runtimeEnv(t)
	p := e.seed("pub", db.SharePublic, map[string]string{
		"index.html": "<html><head><title>t</title></head><body>x</body></html>",
		"app.js":     "var a = '<head>';",
	})

	rec := e.get("/embed/pub/")
	body := rec.Body.String()
	if rec.Code != 200 || strings.Count(body, "<script src=\"/_pa/assets/runtime-") != 1 {
		t.Fatalf("html: %d %q", rec.Code, body)
	}
	if !strings.Contains(body, "<head><script src=\""+runtime.AssetPath+`" data-pa-page="pub" data-pa-version="1" data-pa-current="true"`) ||
		!strings.Contains(body, `data-pa-origin="https://pa.example" data-pa-comments="false"></script><title>`) {
		t.Errorf("tag not right after <head>: %q", body)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "public, no-cache" || rec.Header().Get("Etag") != "" {
		t.Errorf("html headers: cc=%q etag=%q", cc, rec.Header().Get("Etag"))
	}
	on := true
	if err := e.db.UpdatePage(t.Context(), p.ID, db.PagePatch{ViewerComments: &on}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(e.get("/embed/pub/").Body.String(), `data-pa-comments="true"`) {
		t.Error("viewer comments on must say data-pa-comments=true")
	}
	if strings.Contains(e.get("/embed/pub@1/").Body.String(), `data-pa-current="true"`) {
		t.Error("version path must say data-pa-current=false")
	}

	if js := e.get("/embed/pub/app.js").Body.String(); js != "var a = '<head>';" {
		t.Errorf("non-HTML was changed: %q", js)
	}
	asset := e.get(runtime.AssetPath)
	if asset.Code != 200 || !strings.Contains(asset.Body.String(), "window.pa") ||
		!strings.Contains(asset.Header().Get("Cache-Control"), "immutable") {
		t.Errorf("runtime asset: %d %v", asset.Code, asset.Header())
	}

	off := newEnv(t, nil) // PA_RUNTIME off
	off.seed("pub", db.SharePublic, map[string]string{"index.html": "<head></head>"})
	if b := off.get("/embed/pub/").Body.String(); b != "<head></head>" {
		t.Errorf("runtime off still injects: %q", b)
	}
}

func TestRuntimeTokenKind(t *testing.T) {
	e := runtimeEnv(t)
	p := e.seed("pub", db.SharePublic, map[string]string{"index.html": "<head></head>"})
	signer := runtime.Signer{Key: secretKey, TTL: time.Hour}
	kind := func(cookies ...*http.Cookie) string {
		t.Helper()
		m := tokRe.FindStringSubmatch(e.get("/embed/pub/", cookies...).Body.String())
		if m == nil {
			t.Fatal("no token in page")
		}
		c, _, err := signer.Verify(context.Background(), e.db, m[1], e.now)
		if err != nil {
			t.Fatal(err)
		}
		if c.PageID != p.ID || c.Version != 1 || c.Epoch != p.ShareEpoch {
			t.Errorf("claims %+v", c)
		}
		return c.Kind
	}
	if k := kind(); k != runtime.KindPublic {
		t.Errorf("anonymous visit on public page: %q", k)
	}
	if k := kind(e.owner); k != runtime.KindOwner {
		t.Errorf("owner visit: %q", k)
	}
	rec := e.get("/embed/pub/", e.owner)
	if rec.Header().Get("Cache-Control") != "private, no-cache" || rec.Header().Get("Vary") != "Cookie" {
		t.Errorf("owner on public page: cc=%q vary=%q", rec.Header().Get("Cache-Control"), rec.Header().Get("Vary"))
	}
}
