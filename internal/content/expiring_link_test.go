package content

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/ianwijma/personal-artifact/internal/auth"
	"github.com/ianwijma/personal-artifact/internal/config"
	"github.com/ianwijma/personal-artifact/internal/db"
	"github.com/ianwijma/personal-artifact/internal/runtime"
)

func TestSecretLinkKeepsPrint(t *testing.T) {
	e := newEnv(t, nil)
	p := e.seed("lnkp", db.ShareLink, map[string]string{"index.html": "<head></head>x"})
	secret := auth.LinkSecret(secretKey, auth.PageKey(p.Slug, p.ID, p.CreatedAt), p.ShareEpoch)
	for q, want := range map[string]string{
		"?_pa=print":        "/embed/lnkp/?_pa=print",
		"?_pa=review":       "/page/lnkp",
		"?_pa=print&x=1":    "/embed/lnkp/?_pa=print",
		"":                  "/page/lnkp",
		"?x=//evil.example": "/page/lnkp",
	} {
		rec := e.get("/_pa/s/lnkp/" + secret + q)
		if got := rec.Header().Get("Location"); rec.Code != 302 || got != want {
			t.Errorf("%s: %d %q, want %q", q, rec.Code, got, want)
		}
	}
}

func TestExpiringShareLink(t *testing.T) {
	e := newEnv(t, func(c *config.Config) { c.Runtime, c.PageTokenTTL = true, 24*time.Hour })
	p := e.seed("lnk", db.ShareLink, map[string]string{"index.html": "<head></head>secret page"})
	exp := e.now.Add(time.Hour).Unix()
	if err := e.db.UpdatePage(context.Background(), p.ID, db.PagePatch{ShareExpiresAt: &exp}); err != nil {
		t.Fatal(err)
	}
	secret := auth.LinkSecret(secretKey, auth.PageKey(p.Slug, p.ID, p.CreatedAt), p.ShareEpoch)

	// Before expiry: link works, grant works.
	rec := e.get("/_pa/s/lnk/" + secret)
	var grant *http.Cookie
	for _, c := range rec.Result().Cookies() {
		grant = c
	}
	if rec.Code != 302 || grant == nil {
		t.Fatalf("secret link before expiry: %d", rec.Code)
	}
	page := e.getFollow("/embed/lnk/", grant)
	if page.Code != 200 {
		t.Fatalf("grant before expiry: %d", page.Code)
	}
	m := tokRe.FindStringSubmatch(page.Body.String())
	signer := runtime.Signer{Key: secretKey, TTL: 24 * time.Hour}

	// After expiry.
	e.now = e.now.Add(2 * time.Hour)
	rec = e.get("/_pa/s/lnk/" + secret)
	if rec.Code != 410 || !strings.Contains(rec.Body.String(), "expired") || len(rec.Result().Cookies()) != 0 {
		t.Errorf("secret link after expiry: %d %q", rec.Code, rec.Body.String())
	}
	if rec := e.get("/embed/lnk/", grant); rec.Code != 302 || !strings.HasPrefix(rec.Header().Get("Location"), "/login") {
		t.Errorf("old grant after expiry: %d %v", rec.Code, rec.Header().Get("Location"))
	}
	if _, _, err := signer.Verify(context.Background(), e.db, m[1], e.now.Add(-90*time.Minute)); err != nil {
		t.Fatalf("token should be valid before expiry: %v", err) // sanity
	}
	if _, _, err := signer.Verify(context.Background(), e.db, m[1], e.now); err == nil {
		t.Error("link page token still valid after share expiry")
	}
	// A wrong secret still answers like private (no oracle), not 410.
	if rec := e.get("/_pa/s/lnk/wrong"); rec.Code != 302 {
		t.Errorf("wrong secret after expiry: %d", rec.Code)
	}
	// Owner unaffected.
	if rec := e.getFollow("/embed/lnk/", e.owner); rec.Code != 200 {
		t.Errorf("owner after expiry: %d", rec.Code)
	}

	// The owner extends it: the same link and grant work again.
	later := e.now.Add(time.Hour).Unix()
	if err := e.db.UpdatePage(context.Background(), p.ID, db.PagePatch{ShareExpiresAt: &later}); err != nil {
		t.Fatal(err)
	}
	if rec := e.get("/_pa/s/lnk/" + secret); rec.Code != 302 {
		t.Errorf("secret link after extension: %d", rec.Code)
	}
}
