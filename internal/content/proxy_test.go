package content

import (
	"net/http/httptest"
	"testing"
	"time"

	"github.com/ianwijma/personal-artifact/internal/config"
	"github.com/ianwijma/personal-artifact/internal/db"
	"github.com/ianwijma/personal-artifact/internal/runtime"
)

// Wiring of /_pa/proxy to the page token: only an owner token passes the gate.
func TestProxyRouteNeedsOwnerToken(t *testing.T) {
	e := newEnv(t, func(c *config.Config) {
		c.Runtime, c.PageTokenTTL = true, time.Hour
		c.ProxyTimeout, c.ProxyMaxMB = time.Second, 1
	})
	p := e.seed("pub", db.SharePublic, map[string]string{"index.html": "<head></head>"})
	get := func(path, token string) int {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("GET", path, nil)
		if token != "" {
			req.Header.Set("Authorization", "PA-Page "+token)
		}
		e.h.ServeHTTP(rec, req)
		if rec.Header().Get("Access-Control-Allow-Origin") != "*" {
			t.Errorf("%s: no CORS header", path)
		}
		return rec.Code
	}
	for _, path := range []string{"/_pa/proxy/pub/gh/x", "/_pa/proxy/pub/gh"} {
		if code := get(path, ""); code != 401 {
			t.Errorf("%s no token: %d", path, code)
		}
		for _, kind := range []string{runtime.KindLink, runtime.KindPassword, runtime.KindPublic} {
			if code := get(path, e.pageToken(p, kind)); code != 403 {
				t.Errorf("%s %s token: %d", path, kind, code)
			}
		}
		if code := get(path, e.pageToken(p, runtime.KindOwner)); code != 404 { // passed the gate; no such secret
			t.Errorf("%s owner token: %d", path, code)
		}
	}
	if code := get("/_pa/proxy/other/gh/x", e.pageToken(p, runtime.KindOwner)); code != 401 {
		t.Errorf("token for another page: %d", code)
	}
}
