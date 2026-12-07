package runtime

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ianwijma/personal-artifact/internal/db"
)

func TestInject(t *testing.T) {
	tag := Tag(TagParams{Slug: "a", Version: 2, Current: true, Token: "tok", Origin: "https://x"})
	for name, tc := range map[string]struct{ in, want string }{
		"after head":      {"<html><head><title>x</title></head></html>", "<html><head>" + tag + "<title>x</title></head></html>"},
		"head attrs":      {`<HEAD lang="en"><meta></HEAD>`, `<HEAD lang="en">` + tag + `<meta></HEAD>`},
		"header not head": {"<header>h</header>", tag + "<header>h</header>"},
		"no head":         {"<p>hi</p>", tag + "<p>hi</p>"},
		"html no head":    {`<!doctype html><html lang="en"><p>hi</p>`, `<!doctype html><html lang="en">` + tag + `<p>hi</p>`},
		"doctype only":    {"<!DOCTYPE html>\n<p>hi</p>", "<!DOCTYPE html>" + tag + "\n<p>hi</p>"},
	} {
		if got := string(Inject([]byte(tc.in), tag)); got != tc.want {
			t.Errorf("%s: got %q want %q", name, got, tc.want)
		}
	}
	out := string(Inject([]byte("<head></head>"), tag))
	if strings.Count(out, "<script") != 1 {
		t.Errorf("tag injected %d times", strings.Count(out, "<script"))
	}
	big := make([]byte, MaxInjectBytes+1)
	if got := Inject(big, tag); len(got) != len(big) {
		t.Error("body above 10 MB must not be injected")
	}
	if !IsHTML("text/html; charset=utf-8") || IsHTML("text/css") {
		t.Error("IsHTML")
	}
}

type fakePages struct{ p db.Page }

func (f fakePages) GetPageByID(context.Context, int64) (db.Page, error) { return f.p, nil }

func TestTokenVerify(t *testing.T) {
	s := Signer{Key: []byte("0123456789abcdef0123456789abcdef"), TTL: time.Hour}
	now := time.Unix(1_000_000, 0)
	tok := s.Mint(Claims{PageID: 1, Version: 3, Epoch: 5, Kind: KindOwner}, now)
	pg := db.Page{ID: 1, ShareEpoch: 5}
	ctx := context.Background()

	c, _, err := s.Verify(ctx, fakePages{pg}, tok, now)
	if err != nil || c.Kind != KindOwner || c.Version != 3 {
		t.Fatalf("valid token: %+v %v", c, err)
	}
	if _, _, err := s.Verify(ctx, fakePages{pg}, tok, now.Add(2*time.Hour)); err != ErrTokenExpired {
		t.Errorf("expired: %v", err)
	}
	if _, _, err := s.Verify(ctx, fakePages{pg}, tok+"x", now); err == nil {
		t.Error("tampered signature accepted")
	}
	other := Signer{Key: []byte("ffffffffffffffffffffffffffffffff"), TTL: time.Hour}
	if _, _, err := other.Verify(ctx, fakePages{pg}, tok, now); err == nil {
		t.Error("token from another key accepted")
	}
	reused := pg
	reused.CreatedAt = 99
	if _, _, err := s.Verify(ctx, fakePages{reused}, tok, now); err == nil {
		t.Error("token accepted on a new page with a reused id")
	}
	bumped := pg
	bumped.ShareEpoch = 6
	if _, _, err := s.Verify(ctx, fakePages{bumped}, tok, now); err == nil {
		t.Error("epoch mismatch accepted")
	}
	trashed := pg
	ts := now.Unix()
	trashed.TrashedAt = &ts
	if _, _, err := s.Verify(ctx, fakePages{trashed}, tok, now); err == nil {
		t.Error("trashed page accepted")
	}
	// A link token dies with the share link's expiry; an owner token does not.
	linkTok := s.Mint(Claims{PageID: 1, Epoch: 5, Kind: KindLink}, now)
	exp := now.Unix() - 1
	expired := pg
	expired.ShareExpiresAt = &exp
	if _, _, err := s.Verify(ctx, fakePages{expired}, linkTok, now); err == nil {
		t.Error("link token accepted after share expiry")
	}
	if _, _, err := s.Verify(ctx, fakePages{expired}, tok, now); err != nil {
		t.Errorf("owner token must survive share expiry: %v", err)
	}
}

func TestFromRequest(t *testing.T) {
	r := httptest.NewRequest("GET", "/_pa/live/a?t=q", nil)
	r.AddCookie(&http.Cookie{Name: "t", Value: "cookie"})
	if got := FromRequest(r, false); got != "" {
		t.Errorf("query token must need allowQuery, got %q", got)
	}
	if got := FromRequest(r, true); got != "q" {
		t.Errorf("query token: %q", got)
	}
	r.Header.Set("Authorization", "PA-Page hdr")
	if got := FromRequest(r, false); got != "hdr" {
		t.Errorf("header token: %q", got)
	}
}

func TestPreflight(t *testing.T) {
	w := httptest.NewRecorder()
	if !Preflight(w, httptest.NewRequest("OPTIONS", "/_pa/live/a", nil)) {
		t.Fatal("OPTIONS not handled")
	}
	h := w.Result().Header
	if w.Code != 204 || h.Get("Access-Control-Allow-Origin") != "*" || h.Get("Access-Control-Max-Age") != "600" ||
		h.Get("Access-Control-Allow-Headers") != "Authorization, Content-Type, If-Match, Accept, Accept-Language, If-None-Match, If-Modified-Since" ||
		!strings.Contains(h.Get("Access-Control-Allow-Methods"), "PATCH") || !strings.Contains(h.Get("Access-Control-Allow-Methods"), "HEAD") ||
		h.Get("Access-Control-Allow-Credentials") != "" {
		t.Errorf("preflight: %d %v", w.Code, h)
	}
	w = httptest.NewRecorder()
	if Preflight(w, httptest.NewRequest("GET", "/x", nil)) {
		t.Error("GET must not be a preflight")
	}
	if w.Header().Get("Access-Control-Allow-Origin") != "*" {
		t.Error("GET response lacks CORS origin")
	}
}
