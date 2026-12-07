package proxy

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ianwijma/personal-artifact/internal/db"
	"github.com/ianwijma/personal-artifact/internal/runtime"
	"github.com/ianwijma/personal-artifact/internal/secrets"
)

const val = "sk-proxy-secret-VALUE-42"

type seen struct {
	method, path, query string
	header              http.Header
	body                string
}

type fx struct {
	t    *testing.T
	db   *db.DB
	h    *Handler
	mux  *http.ServeMux
	up   *httptest.Server
	key  []byte
	logs *bytes.Buffer
	page db.Page

	mu    sync.Mutex
	calls []seen
}

func (f *fx) hits(path string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		if c.path == path {
			n++
		}
	}
	return n
}

func (f *fx) last() seen {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.calls) == 0 {
		f.t.Fatal("upstream was not called")
	}
	return f.calls[len(f.calls)-1]
}

func newFx(t *testing.T, mut func(*Options)) *fx {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "m.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	f := &fx{t: t, db: d, key: secrets.DeriveKey(bytes.Repeat([]byte("k"), 32)), logs: &bytes.Buffer{}}
	id, err := d.CreatePage(t.Context(), "pg", "pg", nil)
	if err != nil {
		t.Fatal(err)
	}
	f.page, _ = d.GetPageByID(t.Context(), id)

	up := http.NewServeMux()
	up.HandleFunc("/v1/echo", func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.calls = append(f.calls, seen{r.Method, r.URL.Path, r.URL.RawQuery, r.Header.Clone(), string(b)})
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("ETag", `"abc"`)
		w.Header().Add("Set-Cookie", "session=upstream; Path=/")
		w.Header().Set("X-Upstream-Internal", "leak")
		_, _ = w.Write([]byte(`{"ok":true}`))
	})
	up.HandleFunc("/v1/redirect", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.calls = append(f.calls, seen{path: r.URL.Path})
		f.mu.Unlock()
		http.Redirect(w, r, "/v1/echo", http.StatusFound)
	})
	up.HandleFunc("/v1/big", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "4096")
		_, _ = w.Write(bytes.Repeat([]byte("x"), 4096))
	})
	f.up = httptest.NewTLSServer(up)
	t.Cleanup(f.up.Close)

	o := Options{
		DB: d, Key: f.key, Timeout: 5 * time.Second, MaxBytes: 1 << 20, AllowPrivate: true,
		Logger: slog.New(slog.NewTextHandler(f.logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
		Verify: func(r *http.Request) (runtime.Claims, db.Page, bool) {
			kind := r.Header.Get("X-Test-Kind")
			if kind == "" || r.PathValue("id") != "pg" {
				return runtime.Claims{}, db.Page{}, false
			}
			return runtime.Claims{Kind: kind}, f.page, true
		},
	}
	if mut != nil {
		mut(&o)
	}
	f.h = New(o)
	f.h.transport = f.up.Client().Transport // trusts the test certificate
	f.mux = http.NewServeMux()
	f.mux.Handle("/_pa/proxy/{id}/{name}", f.h)
	f.mux.Handle("/_pa/proxy/{id}/{name}/{rest...}", f.h)
	return f
}

// secret stores a secret for the upstream; attach links it to the page.
func (f *fx) secret(name, kind, injName, tmpl string, rate int, attach bool) {
	f.t.Helper()
	ct, nonce, err := secrets.Encrypt(f.key, name, []byte(val))
	if err != nil {
		f.t.Fatal(err)
	}
	s, err := f.db.CreateSecret(f.t.Context(), db.Secret{Name: name, Ciphertext: ct, Nonce: nonce,
		UpstreamBase: f.up.URL + "/v1", InjectKind: kind, InjectName: injName, InjectTemplate: tmpl, RatePerMin: rate})
	if err != nil {
		f.t.Fatal(err)
	}
	if attach {
		if err := f.db.AttachSecret(f.t.Context(), s.ID, f.page.ID); err != nil {
			f.t.Fatal(err)
		}
	}
}

// do sends a request as the given viewer kind. rest is an optional body (when
// its length is odd) followed by header name/value pairs.
func (f *fx) do(kind, method, path string, rest ...string) *httptest.ResponseRecorder {
	f.t.Helper()
	var rd io.Reader
	hdr := rest
	if len(rest)%2 == 1 {
		rd, hdr = strings.NewReader(rest[0]), rest[1:]
	}
	req := httptest.NewRequest(method, path, rd)
	if kind != "" {
		req.Header.Set("X-Test-Kind", kind)
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	rec := httptest.NewRecorder()
	f.mux.ServeHTTP(rec, req)
	return rec
}

func (f *fx) noLeak() {
	f.t.Helper()
	if s := f.logs.String(); strings.Contains(s, val) || strings.Contains(s, "api_key=") {
		f.t.Errorf("secret or upstream query in logs: %s", s)
	}
}

func TestNonOwnerGets403(t *testing.T) {
	f := newFx(t, nil)
	f.secret("gh", "header", "Authorization", "Bearer {{value}}", 60, true)
	for _, kind := range []string{runtime.KindLink, runtime.KindPassword, runtime.KindPublic} {
		rec := f.do(kind, "GET", "/_pa/proxy/pg/gh/echo")
		if rec.Code != 403 || !strings.Contains(rec.Body.String(), "owner_only") {
			t.Errorf("%s: %d %s", kind, rec.Code, rec.Body)
		}
	}
	if f.hits("/v1/echo") != 0 {
		t.Error("a non-owner reached the upstream")
	}
	if rec := f.do("", "GET", "/_pa/proxy/pg/gh/echo"); rec.Code != 401 {
		t.Errorf("no token: %d", rec.Code)
	}
	if rec := f.do(runtime.KindOwner, "OPTIONS", "/_pa/proxy/pg/gh/echo"); rec.Code != 204 || rec.Header().Get("Access-Control-Allow-Origin") != "*" {
		t.Errorf("preflight: %d %v", rec.Code, rec.Header())
	}
}

func TestSecretMustExistAndBeAttached(t *testing.T) {
	f := newFx(t, nil)
	f.secret("loose", "header", "Authorization", "Bearer {{value}}", 60, false)
	for _, name := range []string{"loose", "nope"} {
		if rec := f.do(runtime.KindOwner, "GET", "/_pa/proxy/pg/"+name+"/echo"); rec.Code != 404 {
			t.Errorf("%s: %d", name, rec.Code)
		}
	}
	if f.hits("/v1/echo") != 0 {
		t.Error("an unattached secret was used")
	}
}

func TestOwnerCallInjectsAndFilters(t *testing.T) {
	f := newFx(t, nil)
	f.secret("gh", "header", "Authorization", "Bearer {{value}}", 60, true)
	rec := f.do(runtime.KindOwner, "POST", "/_pa/proxy/pg/gh/echo?a=1", `{"x":1}`,
		"Content-Type", "application/json", "Accept", "application/json", "Cookie", "pa=1", "X-Evil", "1",
		"Authorization", "PA-Page tok", "X-Forwarded-For", "9.9.9.9")
	if rec.Code != 200 || rec.Body.String() != `{"ok":true}` {
		t.Fatalf("call: %d %s", rec.Code, rec.Body)
	}
	got := f.last()
	if got.method != "POST" || got.path != "/v1/echo" || got.query != "a=1" || got.body != `{"x":1}` {
		t.Errorf("upstream saw %+v", got)
	}
	if got.header.Get("Authorization") != "Bearer "+val {
		t.Errorf("injected header: %q", got.header.Get("Authorization"))
	}
	for _, h := range []string{"Cookie", "X-Evil", "X-Forwarded-For"} {
		if got.header.Get(h) != "" {
			t.Errorf("request header %s was forwarded", h)
		}
	}
	if got.header.Get("Content-Type") != "application/json" || got.header.Get("Accept") != "application/json" {
		t.Errorf("allow-listed headers lost: %v", got.header)
	}
	h := rec.Header()
	if h.Get("Set-Cookie") != "" || h.Get("X-Upstream-Internal") != "" {
		t.Errorf("response headers not stripped: %v", h)
	}
	if h.Get("Content-Type") != "application/json" || h.Get("ETag") != `"abc"` || h.Get("Access-Control-Allow-Origin") != "*" {
		t.Errorf("response headers: %v", h)
	}
	if strings.Contains(rec.Body.String()+h.Get("Authorization"), val) {
		t.Error("value in the response")
	}
	f.noLeak()
}

func TestQueryInjection(t *testing.T) {
	f := newFx(t, nil)
	f.secret("qs", "query", "api_key", "{{value}}", 60, true)
	if rec := f.do(runtime.KindOwner, "GET", "/_pa/proxy/pg/qs/echo?q=hi&api_key=evil"); rec.Code != 200 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	q, _ := url.ParseQuery(f.last().query)
	if q.Get("api_key") != val || q.Get("q") != "hi" || len(q["api_key"]) != 1 {
		t.Errorf("upstream query: %v", q)
	}
	f.noLeak()
}

func TestTargetStaysUnderBase(t *testing.T) {
	base, _ := url.Parse("https://api.example.com/v1/")
	for rest, want := range map[string]string{
		"echo":             "/v1/echo",
		"../../admin":      "/v1/admin",
		"a/../../b":        "/v1/b",
		"a//b/./c":         "/v1/a/b/c",
		"dir/":             "/v1/dir/",
		"":                 "/v1/",
		"..%2f..%2fadmin":  "/v1/..%2f..%2fadmin", // not a separator: stays one literal segment
		"//evil.example/x": "/v1/evil.example/x",
	} {
		u := target(base, rest, "", "header", "X", "v")
		if u.Host != "api.example.com" || u.Scheme != "https" || u.Path != want {
			t.Errorf("rest %q -> %s %s%s, want path %s", rest, u.Scheme, u.Host, u.Path, want)
		}
	}
	noSlash, _ := url.Parse("https://api.example.com/v1")
	if u := target(noSlash, "", "", "header", "X", "v"); u.Path != "/v1" {
		t.Errorf("empty rest on base without slash: %s", u.Path)
	}
}

func TestPrivateAddressesBlocked(t *testing.T) {
	f := newFx(t, func(o *Options) { o.AllowPrivate = false })
	f.secret("gh", "header", "Authorization", "Bearer {{value}}", 60, true) // upstream is https://127.0.0.1:port
	rec := f.do(runtime.KindOwner, "GET", "/_pa/proxy/pg/gh/echo")
	if rec.Code != 403 || !strings.Contains(rec.Body.String(), "upstream_blocked") {
		t.Fatalf("loopback: %d %s", rec.Code, rec.Body)
	}
	if f.hits("/v1/echo") != 0 {
		t.Error("blocked upstream was called")
	}

	// Names that resolve to private space, mixed answers, and one lookup per call.
	lookups := 0
	answers := map[string][]net.IP{
		"internal.example": {net.ParseIP("10.1.2.3")},
		"meta.example":     {net.ParseIP("169.254.169.254")},
		"mixed.example":    {net.ParseIP("93.184.216.34"), net.ParseIP("192.168.0.9")},
		"mapped.example":   {net.ParseIP("::ffff:127.0.0.1")},
		"nat64.example":    {net.ParseIP("64:ff9b::7f00:1")},
		"compat.example":   {net.ParseIP("::a00:1")},
		"public.example":   {net.ParseIP("93.184.216.34")},
	}
	f.h.resolve = func(_ context.Context, host string) ([]net.IP, error) {
		lookups++
		return answers[host], nil
	}
	for host, blocked := range map[string]bool{"internal.example": true, "meta.example": true, "mixed.example": true, "mapped.example": true, "nat64.example": true, "compat.example": true, "public.example": false} {
		lookups = 0
		ip, got, err := f.h.pin(t.Context(), host)
		if got != blocked || err != nil || (!blocked && !ip.Equal(net.ParseIP("93.184.216.34"))) || lookups != 1 {
			t.Errorf("%s: ip %v blocked %v err %v lookups %d", host, ip, got, err, lookups)
		}
	}
	for _, lit := range []string{"127.0.0.1", "::1", "10.0.0.1", "172.16.5.5", "192.168.1.1", "169.254.169.254", "fe80::1", "fd00:ec2::254", "0.0.0.0", "100.64.0.1", "224.0.0.1"} {
		if _, got, _ := f.h.pin(t.Context(), lit); !got {
			t.Errorf("%s not blocked", lit)
		}
	}
	if _, got, _ := f.h.pin(t.Context(), "8.8.8.8"); got {
		t.Error("8.8.8.8 blocked")
	}
	f.noLeak()
}

// The transport dials the pinned address, never what the name resolves to now
// (DNS rebinding: the second lookup would answer differently).
func TestDialUsesPinnedAddress(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	accepted := make(chan struct{}, 1)
	go func() {
		if c, err := ln.Accept(); err == nil {
			accepted <- struct{}{}
			c.Close()
		}
	}()
	f := newFx(t, nil)
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	ctx := context.WithValue(t.Context(), pinKey{}, net.ParseIP("127.0.0.1"))
	conn, err := f.h.pinned.DialContext(ctx, "tcp", "rebind.invalid:"+port) // this name never resolves
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	conn.Close()
	select {
	case <-accepted:
	case <-time.After(2 * time.Second):
		t.Error("the pinned address was not dialled")
	}
	if _, err := f.h.pinned.DialContext(t.Context(), "tcp", "127.0.0.1:"+port); err == nil {
		t.Error("dial without a pinned address succeeded")
	}
}

func TestRedirectNotFollowed(t *testing.T) {
	f := newFx(t, nil)
	f.secret("gh", "header", "Authorization", "Bearer {{value}}", 60, true)
	rec := f.do(runtime.KindOwner, "GET", "/_pa/proxy/pg/gh/redirect")
	if rec.Code != 302 {
		t.Fatalf("status %d", rec.Code)
	}
	if f.hits("/v1/redirect") != 1 || f.hits("/v1/echo") != 0 {
		t.Errorf("redirect followed: redirect %d echo %d", f.hits("/v1/redirect"), f.hits("/v1/echo"))
	}
	if rec.Header().Get("Location") != "" {
		t.Errorf("Location leaked to the page: %q", rec.Header().Get("Location"))
	}
}

func TestRateLimitPerSecret(t *testing.T) {
	now := time.Now()
	f := newFx(t, func(o *Options) { o.Now = func() time.Time { return now } })
	f.secret("slow", "header", "Authorization", "Bearer {{value}}", 2, true)
	f.secret("other", "header", "Authorization", "Bearer {{value}}", 60, true)
	for i, want := range []int{200, 200, 429} {
		if rec := f.do(runtime.KindOwner, "GET", "/_pa/proxy/pg/slow/echo"); rec.Code != want {
			t.Errorf("call %d: %d, want %d", i, rec.Code, want)
		}
	}
	if rec := f.do(runtime.KindOwner, "GET", "/_pa/proxy/pg/other/echo"); rec.Code != 200 {
		t.Errorf("another secret is limited: %d", rec.Code)
	}
	now = now.Add(61 * time.Second)
	if rec := f.do(runtime.KindOwner, "GET", "/_pa/proxy/pg/slow/echo"); rec.Code != 200 {
		t.Errorf("after the window: %d", rec.Code)
	}
}

func TestSizeLimitsAndTimeout(t *testing.T) {
	f := newFx(t, func(o *Options) { o.MaxBytes = 1024 })
	f.secret("gh", "header", "Authorization", "Bearer {{value}}", 60, true)
	if rec := f.do(runtime.KindOwner, "POST", "/_pa/proxy/pg/gh/echo", strings.Repeat("x", 2048), "Content-Length", strconv.Itoa(2048)); rec.Code != 413 {
		t.Errorf("big request: %d", rec.Code)
	}
	if rec := f.do(runtime.KindOwner, "GET", "/_pa/proxy/pg/gh/big"); rec.Code != 502 {
		t.Errorf("big response: %d %s", rec.Code, rec.Body)
	}
}

func TestUpstreamFailureAndLogs(t *testing.T) {
	f := newFx(t, nil)
	f.secret("qs", "query", "api_key", "{{value}}", 60, true)
	f.up.Close() // nothing listens any more
	rec := f.do(runtime.KindOwner, "GET", "/_pa/proxy/pg/qs/echo?x=1")
	if rec.Code != 502 || !strings.Contains(rec.Body.String(), "upstream_error") || strings.Contains(rec.Body.String(), val) {
		t.Errorf("upstream down: %d %s", rec.Code, rec.Body)
	}
	f.noLeak()
	if !strings.Contains(f.logs.String(), "127.0.0.1") {
		t.Errorf("upstream host not logged: %s", f.logs)
	}
}

func TestWrongKeyDoesNotLeak(t *testing.T) {
	f := newFx(t, nil)
	f.secret("gh", "header", "Authorization", "Bearer {{value}}", 60, true)
	f.h.o.Key = secrets.DeriveKey(bytes.Repeat([]byte("z"), 32)) // PA_SECRET_KEY changed
	rec := f.do(runtime.KindOwner, "GET", "/_pa/proxy/pg/gh/echo")
	if rec.Code != 500 || f.hits("/v1/echo") != 0 {
		t.Errorf("wrong key: %d", rec.Code)
	}
	f.noLeak()
}
