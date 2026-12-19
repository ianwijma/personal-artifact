package api

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ianwijma/personal-artifact/internal/auth"
	"github.com/ianwijma/personal-artifact/internal/blob"
	"github.com/ianwijma/personal-artifact/internal/config"
	"github.com/ianwijma/personal-artifact/internal/db"
	"github.com/ianwijma/personal-artifact/internal/runtime"
)

const publicURL = "https://pa.example"

type env struct {
	t      *testing.T
	srv    *httptest.Server
	db     *db.DB
	token  string
	broker *runtime.Broker
}

func newEnv(t *testing.T) *env {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "m.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	hash, _ := auth.HashPassword("pw")
	cfg := config.Config{PublicURL: publicURL, SecretKey: bytes.Repeat([]byte("k"), 32), MaxUploadMB: 1, MaxFiles: 50, DataMaxValKB: 64, DataMaxKBPage: 1024, FilesMaxFileMB: 1, FilesMaxMBPage: 2}
	a := &auth.Auth{DB: d, PublicURL: publicURL, OwnerPassHash: hash, SessionTTL: time.Hour, Dev: true}
	broker := runtime.NewBroker()
	h := New(Deps{Config: cfg, DB: d, Blob: blob.NewMem(), Auth: a, Broker: broker}).Handler()
	mux := http.NewServeMux()
	mux.Handle("/api/v1/", h)
	mux.Handle("POST /login", a.LoginHandler())
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	tok, err := auth.CreateToken(t.Context(), d, "laptop")
	if err != nil {
		t.Fatal(err)
	}
	return &env{t: t, srv: srv, db: d, token: tok, broker: broker}
}

// do sends a request with the bearer token (or as owner when cookie is set).
func (e *env) do(method, path string, body io.Reader, ctype string, mod func(*http.Request)) (int, []byte) {
	e.t.Helper()
	req, _ := http.NewRequest(method, e.srv.URL+path, body)
	if ctype != "" {
		req.Header.Set("Content-Type", ctype)
	}
	req.Header.Set("Authorization", "Bearer "+e.token)
	if mod != nil {
		mod(req)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, b
}

func (e *env) json(method, path string, v any) (int, map[string]any) {
	e.t.Helper()
	var r io.Reader
	if v != nil {
		b, _ := json.Marshal(v)
		r = bytes.NewReader(b)
	}
	code, b := e.do(method, path, r, "application/json", nil)
	m := map[string]any{}
	_ = json.Unmarshal(b, &m)
	return code, m
}

func targz(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for n, c := range files {
		if err := tw.WriteHeader(&tar.Header{Name: n, Mode: 0o644, Size: int64(len(c)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		tw.Write([]byte(c))
	}
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

// publish keeps the old test shape: meta "slug" names a page. The server gives
// the ID now, so create without it and rename the row; update by id.
func (e *env) publish(meta any, archive []byte) (int, map[string]any) {
	e.t.Helper()
	mm, ok := meta.(map[string]any)
	if !ok || mm["slug"] == nil {
		return e.publishRaw(meta, archive)
	}
	slug := mm["slug"].(string)
	cp := map[string]any{}
	for k, v := range mm {
		if k != "slug" {
			cp[k] = v
		}
	}
	if _, err := e.db.GetPageBySlug(e.t.Context(), slug); err == nil {
		cp["id"] = slug
		return e.publishRaw(cp, archive)
	}
	code, m := e.publishRaw(cp, archive)
	if code == 201 {
		got, _ := m["slug"].(string)
		if _, err := e.db.ExecContext(e.t.Context(), `UPDATE pages SET slug = ? WHERE slug = ?`, slug, got); err != nil {
			e.t.Fatal(err)
		}
		if _, err := e.db.ExecContext(e.t.Context(), `UPDATE audit_log SET slug = ? WHERE slug = ?`, slug, got); err != nil {
			e.t.Fatal(err)
		}
		m["slug"] = slug
		if u, _ := m["url"].(string); u != "" {
			m["url"] = strings.Replace(u, "/page/"+got, "/page/"+slug, 1)
		}
	}
	return code, m
}

func (e *env) publishRaw(meta any, archive []byte) (int, map[string]any) {
	e.t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	mb, _ := json.Marshal(meta)
	mw.WriteField("meta", string(mb))
	fw, _ := mw.CreateFormFile("archive", "a.tar.gz")
	fw.Write(archive)
	mw.Close()
	code, b := e.do("POST", "/api/v1/publish", &buf, mw.FormDataContentType(), nil)
	m := map[string]any{}
	_ = json.Unmarshal(b, &m)
	return code, m
}

func errCode(m map[string]any) string {
	if em, ok := m["error"].(map[string]any); ok {
		s, _ := em["code"].(string)
		return s
	}
	return ""
}

const helloHTML = `<html><head><title>Hello</title></head><body>hi</body></html>`

func TestPublishIdempotencyAndList(t *testing.T) {
	e := newEnv(t)
	ar := targz(t, map[string]string{"index.html": helloHTML})

	code, m := e.publish(map[string]any{"slug": "demo", "tags": []string{"b", "a"}}, ar)
	if code != 201 || m["created"] != true || m["version"] != float64(1) || m["title"] != "Hello" ||
		m["url"] != publicURL+"/page/demo" || m["share_mode"] != "private" || m["account"] != "laptop" {
		t.Fatalf("%d %v", code, m)
	}
	// Same archive, same meta: unchanged, 200.
	code, m = e.publish(map[string]any{"slug": "demo", "tags": []string{"a", "b"}}, ar)
	if code != 200 || m["created"] != false || m["version"] != float64(1) {
		t.Fatalf("%d %v", code, m)
	}
	// Changed content: new version.
	code, m = e.publish(map[string]any{"slug": "demo"}, targz(t, map[string]string{"index.html": helloHTML + "<!--2-->"}))
	if code != 201 || m["version"] != float64(2) {
		t.Fatalf("%d %v", code, m)
	}
	// Same content as v2 with a meta change (title, expire): page updated, no new version.
	v2 := targz(t, map[string]string{"index.html": helloHTML + "<!--2-->"})
	code, m = e.publish(map[string]any{"slug": "demo", "title": "Renamed", "expire": "7d"}, v2)
	if code != 200 || m["created"] != false || m["version"] != float64(2) || m["title"] != "Renamed" || m["expires_at"] == nil {
		t.Fatalf("%d %v", code, m)
	}
	// Retrying the same meta changes nothing and makes no version.
	code, m = e.publish(map[string]any{"slug": "demo", "title": "Renamed", "expire": "7d"}, v2)
	if code != 200 || m["version"] != float64(2) {
		t.Fatalf("%d %v", code, m)
	}
	// Random slug.
	code, m = e.publish(nil, targz(t, map[string]string{"a.md": "# Doc\n\nbody"}))
	if code != 201 || len(m["slug"].(string)) != 8 || m["kind"] != "markdown" {
		t.Fatalf("%d %v", code, m)
	}

	code, m = e.json("GET", "/api/v1/pages?tag=a", nil)
	pages := m["pages"].([]any)
	if code != 200 || len(pages) != 1 || m["next_cursor"] != nil {
		t.Fatalf("%d %v", code, m)
	}
	code, m = e.json("GET", "/api/v1/pages?limit=1", nil)
	if len(m["pages"].([]any)) != 1 || m["next_cursor"] != "1" {
		t.Fatalf("%v", m)
	}
	if _, m = e.json("GET", "/api/v1/pages?q=nomatch", nil); len(m["pages"].([]any)) != 0 {
		t.Fatalf("%v", m)
	}
	if _, m = e.json("GET", "/api/v1/pages?account=laptop", nil); len(m["pages"].([]any)) != 2 {
		t.Fatalf("%v", m)
	}
	code, m = e.json("GET", "/api/v1/pages/demo", nil)
	if code != 200 || m["versions_count"] != float64(2) || len(m["tags"].([]any)) != 2 {
		t.Fatalf("%d %v", code, m)
	}
	code, m = e.json("GET", "/api/v1/pages/demo/versions", nil)
	if vs := m["versions"].([]any); code != 200 || len(vs) != 2 || vs[0].(map[string]any)["current"] != true {
		t.Fatalf("%d %v", code, m)
	}

	// Archive download contains the source file.
	code, b := e.do("GET", "/api/v1/pages/demo/versions/current/archive", nil, "", nil)
	if code != 200 {
		t.Fatalf("archive %d", code)
	}
	gz, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(gz)
	h, err := tr.Next()
	if err != nil || h.Name != "index.html" {
		t.Fatalf("%v %v", h, err)
	}
}

func TestPublishErrors(t *testing.T) {
	e := newEnv(t)
	good := targz(t, map[string]string{"index.html": helloHTML})

	if code, m := e.publishRaw(map[string]any{"slug": "chosen"}, good); code != 422 || errCode(m) != "invalid_meta" {
		t.Fatalf("%d %v", code, m)
	}
	if code, m := e.publishRaw(map[string]any{"id": "nope"}, good); code != 404 || errCode(m) != "not_found" {
		t.Fatalf("%d %v", code, m)
	}
	if _, err := e.db.GetPageBySlug(t.Context(), "nope"); err == nil {
		t.Fatal("unknown id must not create a page")
	}
	if code, m := e.publish(map[string]any{"tags": []string{"BAD"}}, good); code != 422 || errCode(m) != "invalid_tags" {
		t.Fatalf("%d %v", code, m)
	}
	if code, m := e.publish(map[string]any{"share": "password"}, good); code != 422 || errCode(m) != "invalid_password" {
		t.Fatalf("%d %v", code, m)
	}
	if code, m := e.publish(map[string]any{"expire": "soon"}, good); code != 422 || errCode(m) != "invalid_expire" {
		t.Fatalf("%d %v", code, m)
	}
	if code, m := e.publish(nil, []byte("not a tarball")); code != 422 || errCode(m) != "invalid_archive" {
		t.Fatalf("%d %v", code, m)
	}
	big := make([]byte, 2<<20)
	for i := range big {
		big[i] = byte(i * 7919 >> 3)
	}
	if code, m := e.publish(nil, targz(t, map[string]string{"index.html": helloHTML, "big.bin": string(big)})); code != 413 || errCode(m) != "too_large" {
		t.Fatalf("%d %v", code, m)
	}
	// Slug in trash.
	if code, _ := e.publish(map[string]any{"slug": "gone"}, good); code != 201 {
		t.Fatal(code)
	}
	e.json("DELETE", "/api/v1/pages/gone", nil)
	if code, m := e.publish(map[string]any{"slug": "gone"}, good); code != 409 || errCode(m) != "slug_trashed" {
		t.Fatalf("%d %v", code, m)
	}
	// Auth and not found.
	if code, m := e.json("GET", "/api/v1/pages/nope", nil); code != 404 || errCode(m) != "not_found" {
		t.Fatalf("%d %v", code, m)
	}
	code, b := e.do("GET", "/api/v1/pages", nil, "", func(r *http.Request) { r.Header.Del("Authorization") })
	if code != 401 || !strings.Contains(string(b), `"unauthorized"`) {
		t.Fatalf("%d %s", code, b)
	}
	if code, m := e.json("GET", "/api/v1/whoami", nil); code != 200 || m["token_label"] != "laptop" {
		t.Fatalf("%d %v", code, m)
	}
}

func TestPatchRollbackFlow(t *testing.T) {
	e := newEnv(t)
	e.publish(map[string]any{"slug": "p"}, targz(t, map[string]string{"index.html": helloHTML}))
	e.publish(map[string]any{"slug": "p"}, targz(t, map[string]string{"index.html": helloHTML + "<!--2-->"}))

	code, m := e.json("PATCH", "/api/v1/pages/p", map[string]any{"title": "New", "tags": []string{"x"}, "expires_at": "3d", "idle_exempt": true})
	if code != 200 || m["title"] != "New" || m["expires_at"] == nil || m["idle_exempt"] != true || len(m["tags"].([]any)) != 1 {
		t.Fatalf("%d %v", code, m)
	}
	code, m = e.json("PATCH", "/api/v1/pages/p", map[string]any{"expires_at": nil})
	if code != 200 || m["expires_at"] != nil || m["title"] != "New" {
		t.Fatalf("%d %v", code, m)
	}
	if code, m = e.json("PATCH", "/api/v1/pages/p", map[string]any{"expires_at": "2001-01-01T00:00:00Z"}); code != 422 || errCode(m) != "invalid_expire" {
		t.Fatalf("%d %v", code, m)
	}

	code, m = e.json("POST", "/api/v1/pages/p/rollback", map[string]any{"to": 1})
	if code != 200 || m["number"] != float64(3) || m["current"] != true {
		t.Fatalf("%d %v", code, m)
	}
	if _, m = e.json("GET", "/api/v1/pages/p", nil); m["version"] != float64(3) {
		t.Fatalf("%v", m)
	}
	if code, m = e.json("POST", "/api/v1/pages/p/rollback", map[string]any{"to": 99}); code != 404 {
		t.Fatalf("%d %v", code, m)
	}
	// Rolled-back version 3 has the manifest of v1: re-publish of v1 content is unchanged.
	if code, m = e.publish(map[string]any{"slug": "p"}, targz(t, map[string]string{"index.html": helloHTML})); code != 200 {
		t.Fatalf("%d %v", code, m)
	}
}

func TestRestoreIdleResetsIdleClock(t *testing.T) {
	e := newEnv(t)
	e.publish(map[string]any{"slug": "i"}, targz(t, map[string]string{"index.html": helloHTML}))
	old := time.Now().AddDate(0, 0, -90).Unix()
	if _, err := e.db.ExecContext(t.Context(), `UPDATE pages SET last_viewed_at = ?, trashed_at = ?, trash_reason = 'idle' WHERE slug = 'i'`, old, old); err != nil {
		t.Fatal(err)
	}
	if code, m := e.json("POST", "/api/v1/pages/i/restore", nil); code != 200 {
		t.Fatalf("%d %v", code, m)
	}
	p, _ := e.db.GetPageBySlug(t.Context(), "i")
	if p.TrashedAt != nil || p.LastViewedAt == nil || *p.LastViewedAt < time.Now().Unix()-60 {
		t.Fatalf("last_viewed_at not reset: %+v", p)
	}
	// A manual trash keeps its last_viewed_at.
	if _, err := e.db.ExecContext(t.Context(), `UPDATE pages SET last_viewed_at = ?, trashed_at = ?, trash_reason = 'manual' WHERE slug = 'i'`, old, old); err != nil {
		t.Fatal(err)
	}
	e.json("POST", "/api/v1/pages/i/restore", nil)
	if p, _ = e.db.GetPageBySlug(t.Context(), "i"); p.LastViewedAt == nil || *p.LastViewedAt != old {
		t.Fatalf("manual restore changed last_viewed_at: %+v", p)
	}
}

func TestShareAndTrashFlow(t *testing.T) {
	e := newEnv(t)
	e.publish(map[string]any{"slug": "s"}, targz(t, map[string]string{"index.html": helloHTML}))
	epoch := func() int64 {
		p, err := e.db.GetPageBySlug(t.Context(), "s")
		if err != nil {
			t.Fatal(err)
		}
		return p.ShareEpoch
	}
	e0 := epoch()

	code, m := e.json("PUT", "/api/v1/pages/s/share", map[string]any{"mode": "link"})
	link1, _ := m["secret_url"].(string)
	if code != 200 || m["mode"] != "link" || !strings.HasPrefix(link1, publicURL+"/_pa/s/s/") || epoch() != e0+1 {
		t.Fatalf("%d %v", code, m)
	}
	code, m = e.json("PUT", "/api/v1/pages/s/share", map[string]any{"mode": "link", "rotate": true})
	if link2, _ := m["secret_url"].(string); code != 200 || link2 == link1 || epoch() != e0+2 {
		t.Fatalf("%d %v", code, m)
	}
	if _, m = e.json("PUT", "/api/v1/pages/s/share", map[string]any{"mode": "password"}); errCode(m) != "invalid_password" {
		t.Fatalf("%v", m)
	}
	code, m = e.json("PUT", "/api/v1/pages/s/share", map[string]any{"mode": "password", "password": "secret"})
	if code != 200 || m["secret_url"] != nil || epoch() != e0+3 {
		t.Fatalf("%d %v", code, m)
	}
	p, _ := e.db.GetPageBySlug(t.Context(), "s")
	if ok, _ := auth.VerifyPassword("secret", p.PasswordHash); !ok || !strings.HasPrefix(p.PasswordHash, "$argon2id$") {
		t.Fatal("password not hashed with argon2id")
	}
	// Same password again: no epoch bump.
	if code, m = e.json("PUT", "/api/v1/pages/s/share", map[string]any{"mode": "password", "password": "secret"}); code != 200 || epoch() != e0+3 {
		t.Fatalf("same password bumped epoch: %d %v", code, m)
	}
	if code, m = e.json("PUT", "/api/v1/pages/s/share", map[string]any{"mode": "bogus"}); code != 422 || errCode(m) != "invalid_share" {
		t.Fatalf("%d %v", code, m)
	}
	e.json("PUT", "/api/v1/pages/s/share", map[string]any{"mode": "public"})
	if p, _ = e.db.GetPageBySlug(t.Context(), "s"); p.ShareMode != "public" || p.PasswordHash != "" {
		t.Fatalf("%+v", p)
	}

	// Purge needs trash first.
	if code, m = e.json("DELETE", "/api/v1/pages/s?purge=true", nil); code != 409 || errCode(m) != "conflict" {
		t.Fatalf("%d %v", code, m)
	}
	if code, m = e.json("DELETE", "/api/v1/pages/s", nil); code != 200 || m["trashed_at"] == nil || m["trash_reason"] != "manual" {
		t.Fatalf("%d %v", code, m)
	}
	if _, m = e.json("GET", "/api/v1/pages", nil); len(m["pages"].([]any)) != 0 {
		t.Fatalf("%v", m)
	}
	if _, m = e.json("GET", "/api/v1/pages?state=trash", nil); len(m["pages"].([]any)) != 1 {
		t.Fatalf("%v", m)
	}
	if code, m = e.json("POST", "/api/v1/pages/s/restore", nil); code != 200 || m["trashed_at"] != nil {
		t.Fatalf("%d %v", code, m)
	}
	if code, _ = e.json("POST", "/api/v1/pages/s/restore", nil); code != 409 {
		t.Fatal(code)
	}
	// Restore of an expired page clears expires_at.
	p, _ = e.db.GetPageBySlug(t.Context(), "s")
	past := time.Now().Add(-time.Hour).Unix()
	e.db.UpdatePage(t.Context(), p.ID, db.PagePatch{ExpiresAt: &past})
	e.db.TrashPage(t.Context(), p.ID, db.TrashExpired)
	if code, m = e.json("POST", "/api/v1/pages/s/restore", nil); code != 200 || m["expires_at"] != nil {
		t.Fatalf("%d %v", code, m)
	}
	e.json("DELETE", "/api/v1/pages/s", nil)
	if code, _ = e.json("DELETE", "/api/v1/pages/s?purge=true", nil); code != 204 {
		t.Fatal(code)
	}
	if code, _ = e.json("GET", "/api/v1/pages/s", nil); code != 404 {
		t.Fatal(code)
	}
}

func TestTokensFlow(t *testing.T) {
	e := newEnv(t)
	// Bearer is rejected.
	if code, m := e.json("GET", "/api/v1/tokens", nil); code != 403 || errCode(m) != "forbidden" {
		t.Fatalf("%d %v", code, m)
	}
	// Owner session via login cookie.
	resp, err := http.Post(e.srv.URL+"/login", "application/json", strings.NewReader(`{"password":"pw"}`))
	if err != nil || resp.StatusCode != 204 {
		t.Fatalf("login %v %v", err, resp)
	}
	cookie := resp.Cookies()[0]
	owner := func(method, path, body string, origin bool) (int, map[string]any) {
		code, b := e.do(method, path, strings.NewReader(body), "application/json", func(r *http.Request) {
			r.Header.Del("Authorization")
			r.AddCookie(cookie)
			if origin {
				r.Header.Set("Origin", publicURL)
			}
		})
		m := map[string]any{}
		_ = json.Unmarshal(b, &m)
		return code, m
	}
	if code, _ := owner("POST", "/api/v1/tokens", `{"label":"ci"}`, false); code != 403 {
		t.Fatalf("missing origin: %d", code)
	}
	code, m := owner("POST", "/api/v1/tokens", `{"label":"ci"}`, true)
	plain, _ := m["token"].(string)
	if code != 201 || !strings.HasPrefix(plain, "pa_") || m["label"] != "ci" {
		t.Fatalf("%d %v", code, m)
	}
	if code, m = owner("POST", "/api/v1/tokens", `{"label":"ci"}`, true); code != 409 {
		t.Fatalf("%d %v", code, m)
	}
	code, m = owner("GET", "/api/v1/tokens", "", false)
	toks := m["tokens"].([]any)
	if code != 200 || len(toks) != 2 || toks[1].(map[string]any)["token"] != nil {
		t.Fatalf("%d %v", code, m)
	}
	if code, _ = owner("GET", "/api/v1/whoami", "", false); code != 200 {
		t.Fatal(code)
	}
	id := int(toks[1].(map[string]any)["id"].(float64))
	if code, _ = owner("DELETE", "/api/v1/tokens/"+strconv.Itoa(id), "", true); code != 204 {
		t.Fatal(code)
	}
	// Revoked token no longer authenticates.
	e.token = plain
	if code, _ := e.json("GET", "/api/v1/whoami", nil); code != 401 {
		t.Fatal(code)
	}
	if code, _ = owner("DELETE", "/api/v1/tokens/999", "", true); code != 404 {
		t.Fatal(code)
	}
}
