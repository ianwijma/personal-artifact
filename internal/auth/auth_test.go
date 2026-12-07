package auth

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ianwijma/personal-artifact/internal/db"
)

func testAuth(t *testing.T) *Auth {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "m.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	h, err := HashPassword("hunter2")
	if err != nil {
		t.Fatal(err)
	}
	return &Auth{DB: d, PublicURL: "https://pa.example", OwnerPassHash: h, SessionTTL: time.Hour,
		LoginLimiter: NewLimiter(5, 15*time.Minute)}
}

func TestPassword(t *testing.T) {
	h, _ := HashPassword("pw")
	if !strings.HasPrefix(h, "$argon2id$v=19$") {
		t.Fatal(h)
	}
	if ok, err := VerifyPassword("pw", h); !ok || err != nil {
		t.Fatal("good password rejected")
	}
	if ok, _ := VerifyPassword("nope", h); ok {
		t.Fatal("bad password accepted")
	}
	if _, err := VerifyPassword("pw", "garbage"); err == nil {
		t.Fatal("malformed hash accepted")
	}
}

func TestTokenLifecycle(t *testing.T) {
	a := testAuth(t)
	ctx := context.Background()
	plain, err := CreateToken(ctx, a.DB, "laptop")
	if err != nil {
		t.Fatal(err)
	}
	if len(plain) != 46 || !strings.HasPrefix(plain, "pa_") {
		t.Fatalf("bad format %q", plain)
	}
	tok, err := VerifyToken(ctx, a.DB, plain)
	if err != nil || tok.Label != "laptop" || tok.Prefix != plain[:8] || tok.Hash == plain {
		t.Fatalf("%+v %v", tok, err)
	}
	if _, err := VerifyToken(ctx, a.DB, plain+"x"); err == nil {
		t.Fatal("wrong token accepted")
	}
	if err := a.DB.RevokeToken(ctx, "laptop"); err != nil {
		t.Fatal(err)
	}
	if _, err := VerifyToken(ctx, a.DB, plain); err == nil {
		t.Fatal("revoked token accepted")
	}
}

func TestBearerMiddleware(t *testing.T) {
	a := testAuth(t)
	plain, _ := CreateToken(context.Background(), a.DB, "ci")
	var got Identity
	h := a.BearerMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, _ = IdentityFrom(r.Context())
	}))
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest("GET", "/", nil))
	if rr.Code != 401 {
		t.Fatalf("no header: %d", rr.Code)
	}
	r := httptest.NewRequest("GET", "/", nil)
	r.Header.Set("Authorization", "Bearer "+plain)
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, r)
	if rr.Code != 200 || got.TokenLabel != "ci" {
		t.Fatalf("%d %+v", rr.Code, got)
	}
	tok, _ := a.DB.GetTokenByLabel(context.Background(), "ci")
	if tok.LastUsedAt == nil {
		t.Fatal("last_used_at not set")
	}
}

func login(t *testing.T, a *Auth, pw string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest("POST", "/login", strings.NewReader(url.Values{"password": {pw}, "next": {"/details/x"}}.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.RemoteAddr = "1.2.3.4:5"
	rr := httptest.NewRecorder()
	a.LoginHandler().ServeHTTP(rr, r)
	return rr
}

func TestLoginSessionLogout(t *testing.T) {
	a := testAuth(t)
	rr := login(t, a, "hunter2")
	if rr.Code != 303 || rr.Header().Get("Location") != "/details/x" {
		t.Fatalf("%d %v", rr.Code, rr.Header())
	}
	c := rr.Result().Cookies()[0]
	if c.Name != "__Host-pa_session" || !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode || c.Path != "/" {
		t.Fatalf("cookie attrs %+v", c)
	}
	r := httptest.NewRequest("GET", "/", nil)
	r.AddCookie(c)
	if !a.OwnerFromRequest(r) {
		t.Fatal("session not accepted")
	}
	// logout
	lr := httptest.NewRequest("POST", "/logout", nil)
	lr.AddCookie(c)
	a.LogoutHandler().ServeHTTP(httptest.NewRecorder(), lr)
	if a.OwnerFromRequest(r) {
		t.Fatal("session survived logout")
	}
}

func TestSessionCookieRenewed(t *testing.T) {
	a := testAuth(t)
	a.SessionTTL = 24 * time.Hour
	c := login(t, a, "hunter2").Result().Cookies()[0]
	old := timeNow
	t.Cleanup(func() { timeNow = old })
	timeNow = func() time.Time { return old().Add(2 * time.Hour) }
	r := httptest.NewRequest("GET", "/", nil)
	r.AddCookie(c)
	rr := httptest.NewRecorder()
	if !a.ownerSession(rr, r) || len(rr.Result().Cookies()) != 1 {
		t.Fatalf("cookie not renewed: %v", rr.Header())
	}
}

func TestSessionExpiry(t *testing.T) {
	a := testAuth(t)
	c := login(t, a, "hunter2").Result().Cookies()[0]
	old := timeNow
	t.Cleanup(func() { timeNow = old })
	timeNow = func() time.Time { return old().Add(2 * time.Hour) }
	r := httptest.NewRequest("GET", "/", nil)
	r.AddCookie(c)
	if a.OwnerFromRequest(r) {
		t.Fatal("expired session accepted")
	}
}

func TestLoginRateLimitAndJSON(t *testing.T) {
	a := testAuth(t)
	for i := 0; i < 5; i++ {
		if rr := login(t, a, "bad"); rr.Code != 401 {
			t.Fatalf("attempt %d: %d", i, rr.Code)
		}
	}
	if rr := login(t, a, "hunter2"); rr.Code != 429 {
		t.Fatalf("want 429, got %d", rr.Code)
	}
	a.LoginLimiter.Reset("1.2.3.4")
	r := httptest.NewRequest("POST", "/login", strings.NewReader(`{"password":"hunter2"}`))
	r.Header.Set("Content-Type", "application/json")
	rr := httptest.NewRecorder()
	a.LoginHandler().ServeHTTP(rr, r)
	if rr.Code != 204 {
		t.Fatalf("json login: %d", rr.Code)
	}
}

func TestSafeNext(t *testing.T) {
	for in, want := range map[string]string{"/a": "/a", "//evil.com": "/", "https://x": "/", "": "/", "/\\x": "/", "/%09/evil.com": "/%09/evil.com", "/\t/evil.com": "/", "/\n/x": "/"} {
		if got := safeNext(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
}

func TestAPIMiddlewareOrigin(t *testing.T) {
	a := testAuth(t)
	cookie := login(t, a, "hunter2").Result().Cookies()[0]
	h := a.APIMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	do := func(method, origin string, withCookie bool) int {
		r := httptest.NewRequest(method, "/api/v1/x", nil)
		if withCookie {
			r.AddCookie(cookie)
		}
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, r)
		return rr.Code
	}
	cases := []struct {
		name         string
		method, orig string
		cookie       bool
		want         int
	}{
		{"get no origin", "GET", "", true, 200},
		{"post right origin", "POST", "https://pa.example", true, 200},
		{"post null origin", "POST", "null", true, 403},
		{"post other origin", "POST", "https://evil.example", true, 403},
		{"post no origin", "POST", "", true, 403},
		{"anonymous", "GET", "", false, 401},
	}
	for _, c := range cases {
		if got := do(c.method, c.orig, c.cookie); got != c.want {
			t.Errorf("%s: got %d want %d", c.name, got, c.want)
		}
	}
	// Bearer is not subject to the Origin check and is not owner.
	plain, _ := CreateToken(context.Background(), a.DB, "t")
	r := httptest.NewRequest("POST", "/api/v1/x", nil)
	r.Header.Set("Authorization", "Bearer "+plain)
	var id Identity
	rr := httptest.NewRecorder()
	a.APIMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, _ = IdentityFrom(r.Context())
	})).ServeHTTP(rr, r)
	if rr.Code != 200 || id.Owner || id.TokenLabel != "t" {
		t.Fatalf("bearer: %d %+v", rr.Code, id)
	}
	rr = httptest.NewRecorder()
	RequireOwner(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {})).
		ServeHTTP(rr, r.WithContext(context.WithValue(r.Context(), ctxKey{}, id)))
	if rr.Code != 403 {
		t.Fatalf("RequireOwner with token: %d", rr.Code)
	}
}

func TestLimiter(t *testing.T) {
	now := time.Unix(1000, 0)
	l := NewLimiter(2, time.Minute)
	l.now = func() time.Time { return now }
	l.Fail("a")
	l.Fail("a")
	if !l.Blocked("a") || l.Blocked("b") {
		t.Fatal("block state wrong")
	}
	now = now.Add(61 * time.Second)
	if l.Blocked("a") {
		t.Fatal("not released after window")
	}
}

func TestClientIP(t *testing.T) {
	_, trusted, _ := net.ParseCIDR("10.0.0.0/8")
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "10.0.0.5:1"
	r.Header.Set("X-Forwarded-For", "9.9.9.9, 7.7.7.7, 10.0.0.2")
	if got := ClientIP(r, []*net.IPNet{trusted}); got != "7.7.7.7" {
		t.Fatal(got)
	}
	r.RemoteAddr = "8.8.8.8:1"
	if got := ClientIP(r, []*net.IPNet{trusted}); got != "8.8.8.8" {
		t.Fatal(got)
	}
}

func TestGrantAndLinkSecret(t *testing.T) {
	key := []byte("0123456789abcdef0123456789abcdef")
	now := int64(1000)
	g := SignGrant(key, "my-page", GrantPassword, 3, now+100)
	if k, ok := VerifyGrant(key, g, "my-page", 3, now); !ok || k != GrantPassword {
		t.Fatal("valid grant rejected")
	}
	for name, c := range map[string]struct {
		key   []byte
		id    string
		epoch int64
		now   int64
	}{
		"other page": {key, "other", 3, now},
		"epoch bump": {key, "my-page", 4, now},
		"expired":    {key, "my-page", 3, now + 100},
		"other key":  {[]byte("zzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzz"), "my-page", 3, now},
	} {
		if _, ok := VerifyGrant(c.key, g, c.id, c.epoch, c.now); ok {
			t.Errorf("%s accepted", name)
		}
	}
	if _, ok := VerifyGrant(key, g+"x", "my-page", 3, now); ok {
		t.Error("tampered accepted")
	}
	s := LinkSecret(key, "my-page", 1)
	if len(s) != 26 || s != LinkSecret(key, "my-page", 1) || s == LinkSecret(key, "my-page", 2) {
		t.Fatalf("link secret %q", s)
	}
	if !CheckLinkSecret(key, "my-page", 1, s) || CheckLinkSecret(key, "my-page", 2, s) {
		t.Fatal("check wrong")
	}
	if GrantCookieName("p", false) != "__Host-pa_g_p" || GrantCookieName("p", true) != "pa_g_p" {
		t.Fatal("cookie name")
	}
}
