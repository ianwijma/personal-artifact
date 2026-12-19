package cli

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ianwijma/personal-artifact/internal/api"
	"github.com/ianwijma/personal-artifact/internal/auth"
	"github.com/ianwijma/personal-artifact/internal/blob"
	"github.com/ianwijma/personal-artifact/internal/config"
	"github.com/ianwijma/personal-artifact/internal/db"
)

type env struct {
	t      *testing.T
	srv    *httptest.Server
	token  string
	config string
	server string
	d      *db.DB
}

// pub publishes file as the page named slug (JSON result). The server gives
// the ID, so a new page is created and its row renamed; an existing one is updated by --id.
func (e *env) pub(slug, file string, extra ...string) map[string]any {
	e.t.Helper()
	if _, err := e.d.GetPageBySlug(e.t.Context(), slug); err == nil {
		return e.ok("", append([]string{"publish", file, "--id", slug}, extra...)...)
	}
	m := e.ok("", append([]string{"publish", file}, extra...)...)
	got, _ := m["slug"].(string)
	if _, err := e.d.ExecContext(e.t.Context(), `UPDATE pages SET slug = ? WHERE slug = ?`, slug, got); err != nil {
		e.t.Fatal(err)
	}
	if _, err := e.d.ExecContext(e.t.Context(), `UPDATE audit_log SET slug = ? WHERE slug = ?`, slug, got); err != nil {
		e.t.Fatal(err)
	}
	m["slug"] = slug
	return m
}

func newEnv(t *testing.T) *env {
	t.Helper()
	backoff = time.Millisecond
	d, err := db.Open(filepath.Join(t.TempDir(), "m.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	const pub = "https://pa.example"
	hash, _ := auth.HashPassword("pw")
	cfg := config.Config{PublicURL: pub, SecretKey: bytes.Repeat([]byte("k"), 32), MaxUploadMB: 1, MaxFiles: 50, DataMaxValKB: 64, DataMaxKBPage: 1024, FilesMaxFileMB: 1, FilesMaxMBPage: 2}
	a := &auth.Auth{DB: d, PublicURL: pub, OwnerPassHash: hash, SessionTTL: time.Hour, Dev: true}
	mux := http.NewServeMux()
	mux.Handle("/api/v1/", api.New(api.Deps{Config: cfg, DB: d, Blob: blob.NewMem(), Auth: a}).Handler())
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	tok, err := auth.CreateToken(t.Context(), d, "laptop")
	if err != nil {
		t.Fatal(err)
	}
	return &env{t: t, srv: srv, token: tok, config: t.TempDir(), server: srv.URL, d: d}
}

// pa runs the CLI with PA_SERVER and PA_TOKEN set.
func (e *env) pa(stdin string, args ...string) (int, string, string) {
	e.t.Helper()
	vars := map[string]string{"XDG_CONFIG_HOME": e.config, "PA_SERVER": e.server, "PA_TOKEN": e.token}
	return e.paEnv(vars, stdin, args...)
}

func (e *env) paEnv(vars map[string]string, stdin string, args ...string) (int, string, string) {
	var out, errb bytes.Buffer
	code := Run(args, strings.NewReader(stdin), &out, &errb, func(k string) string { return vars[k] })
	return code, out.String(), errb.String()
}

// js runs the CLI with --json and decodes the single stdout object.
func (e *env) js(stdin string, args ...string) (int, map[string]any) {
	e.t.Helper()
	code, out, _ := e.pa(stdin, append([]string{"--json"}, args...)...)
	m := map[string]any{}
	if err := json.Unmarshal([]byte(out), &m); err != nil {
		e.t.Fatalf("%v: stdout is not one JSON object: %q", args, out)
	}
	return code, m
}

func (e *env) ok(stdin string, args ...string) map[string]any {
	e.t.Helper()
	code, m := e.js(stdin, args...)
	if code != 0 {
		e.t.Fatalf("%v: exit %d: %v", args, code, m)
	}
	return m
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func errCode(m map[string]any) string {
	e, _ := m["error"].(map[string]any)
	s, _ := e["code"].(string)
	return s
}

func TestExitCodes(t *testing.T) {
	e := newEnv(t)
	dir := t.TempDir()
	write(t, filepath.Join(dir, "a.md"), "# Hi\n")

	closed := httptest.NewServer(http.NotFoundHandler())
	closedURL := closed.URL
	closed.Close()

	cases := []struct {
		name string
		vars map[string]string
		args []string
		exit int
		code string
	}{
		{"bad token", map[string]string{"PA_TOKEN": "pa_nope"}, []string{"whoami"}, 3, "unauthorized"},
		{"no token", map[string]string{"PA_TOKEN": ""}, []string{"whoami"}, 3, "unauthorized"},
		{"not found", nil, []string{"info", "nope"}, 4, "not_found"},
		{"slug flag removed", nil, []string{"publish", filepath.Join(dir, "a.md"), "--slug", "x"}, 2, "usage"},
		{"unknown id", nil, []string{"publish", filepath.Join(dir, "a.md"), "--id", "nope"}, 4, "not_found"},
		{"unreachable", map[string]string{"PA_SERVER": closedURL}, []string{"whoami"}, 7, "unreachable"},
		{"usage: no slug", nil, []string{"info"}, 2, "usage"},
		{"usage: unknown command", nil, []string{"frobnicate"}, 2, "usage"},
		{"usage: bad flag", nil, []string{"list", "--nope"}, 2, "usage"},
		{"usage: no server", map[string]string{"PA_SERVER": ""}, []string{"whoami"}, 2, "usage"},
	}
	for _, c := range cases {
		vars := map[string]string{"XDG_CONFIG_HOME": e.config, "PA_SERVER": e.server, "PA_TOKEN": e.token}
		for k, v := range c.vars {
			vars[k] = v
		}
		code, out, errOut := e.paEnv(vars, "", append([]string{"--json"}, c.args...)...)
		if code != c.exit {
			t.Errorf("%s: exit %d, want %d (%s)", c.name, code, c.exit, out)
			continue
		}
		m := map[string]any{}
		if err := json.Unmarshal([]byte(out), &m); err != nil {
			t.Errorf("%s: stdout not one JSON object: %q", c.name, out)
			continue
		}
		if c.code != "" && errCode(m) != c.code {
			t.Errorf("%s: code %q, want %q", c.name, errCode(m), c.code)
		}
		if errCode(m) == "" {
			t.Errorf("%s: no error code in %v", c.name, m)
		}
		if errOut != "" {
			t.Errorf("%s: stderr should be empty in json mode: %q", c.name, errOut)
		}
	}

	// 409: slug in trash.
	e.pub("gone", filepath.Join(dir, "a.md"))
	e.ok("", "rm", "gone")
	code, m := e.js("", "publish", filepath.Join(dir, "a.md"), "--id", "gone")
	if code != 5 || errCode(m) != "slug_trashed" {
		t.Errorf("trashed publish: exit %d %v", code, m)
	}
	// 422 via invalid archive content: empty directory is a local usage error.
	code, _ = e.js("", "publish", t.TempDir())
	if code != 2 {
		t.Errorf("empty dir: exit %d", code)
	}
	// Human mode: error on stderr, nothing on stdout.
	code, out, errOut := e.pa("", "info", "nope")
	if code != 4 || out != "" || !strings.HasPrefix(errOut, "error:") {
		t.Errorf("human error: %d %q %q", code, out, errOut)
	}
}

func TestCallRetryPolicy(t *testing.T) {
	backoff = time.Millisecond
	hits := map[string]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		k := r.Method + " " + r.URL.Path
		hits[k]++
		if hits[k] == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	a := &app{server: srv.URL, token: "t"}
	if _, err := a.call("GET", "/x", nil, ""); err != nil {
		t.Errorf("GET should retry 503: %v", err)
	}
	if _, err := a.call("POST", "/api/v1/publish", nil, ""); err == nil {
		t.Errorf("publish without id must not retry 503")
	}
	hits["POST /api/v1/publish"] = 0
	a.publishID = true
	if _, err := a.call("POST", "/api/v1/publish", nil, ""); err != nil {
		t.Errorf("publish with id should retry 503: %v", err)
	}
	if _, err := a.call("DELETE", "/y", nil, ""); err == nil {
		t.Errorf("DELETE must not retry 503")
	}
	if hits["DELETE /y"] != 1 {
		t.Errorf("DELETE hits = %d, want 1", hits["DELETE /y"])
	}
}

func TestPublish(t *testing.T) {
	e := newEnv(t)
	root := t.TempDir()
	write(t, filepath.Join(root, "site", "index.html"), "<html><head><title>T</title></head><body>hi</body></html>")
	write(t, filepath.Join(root, "site", "css", "a.css"), "body{}")
	write(t, filepath.Join(root, "site", ".git", "config"), "x")
	write(t, filepath.Join(root, "site", ".DS_Store"), "x")
	write(t, filepath.Join(root, "note.md"), "# Note\n\nhello\n")

	// Human mode: only the URL on stdout.
	code, out, _ := e.pa("", "publish", filepath.Join(root, "note.md"), "--tag", "a", "--tag", "b")
	if u := strings.TrimSpace(out); code != 0 || !strings.HasPrefix(u, "https://pa.example/page/") || strings.Contains(u, " ") {
		t.Fatalf("publish file: %d %q", code, out)
	}
	id := strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(out), "https://pa.example/page/"), "/")
	m := e.ok("", "publish", filepath.Join(root, "note.md"), "--id", id)
	if m["created"] != false || m["version"] != float64(1) {
		t.Fatalf("re-publish not idempotent: %v", m)
	}

	// Flags after the positional, global flag after the command.
	m = e.pub("site", filepath.Join(root, "site"), "--title", "Site", "--expire", "7d")
	if m["created"] != true || m["title"] != "Site" || m["expires_at"] == nil {
		t.Fatalf("publish dir: %v", m)
	}
	out2 := t.TempDir()
	pm := e.ok("", "pull", "site", "--out", filepath.Join(out2, "x"))
	files, _ := pm["files"].([]any)
	if len(files) != 2 {
		t.Fatalf("pulled files %v (.git/.DS_Store must be skipped)", files)
	}
	m = e.pub("site", filepath.Join(root, "site"))
	if m["created"] != false {
		t.Fatalf("dir re-publish: %v", m)
	}
}

func TestCommandsFlow(t *testing.T) {
	e := newEnv(t)
	root := t.TempDir()
	write(t, filepath.Join(root, "p.md"), "# One\n")
	write(t, filepath.Join(root, "p2.md"), "# Two\n")

	// login with config only (no env), then use the saved config.
	vars := map[string]string{"XDG_CONFIG_HOME": e.config}
	code, out, _ := e.paEnv(vars, e.token+"\n", "--json", "login", "--server", e.server+"/")
	if code != 0 || !strings.Contains(out, `"token_label":"laptop"`) {
		t.Fatalf("login: %d %q", code, out)
	}
	cfgPath := filepath.Join(e.config, "pa", "config.json")
	st, err := os.Stat(cfgPath)
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("config perms: %v %v", st, err)
	}
	code, out, _ = e.paEnv(vars, "", "--json", "whoami")
	if code != 0 || !strings.Contains(out, `"token_label":"laptop"`) || !strings.Contains(out, `"server"`) {
		t.Fatalf("whoami via config: %d %q", code, out)
	}
	// Bad login does not overwrite config.
	if code, _, _ = e.paEnv(vars, "pa_bad", "login", "--server", e.server); code != 3 {
		t.Fatalf("bad login exit %d", code)
	}
	// env overrides file; flag overrides env.
	code, _, _ = e.paEnv(map[string]string{"XDG_CONFIG_HOME": e.config, "PA_TOKEN": "pa_bad"}, "", "whoami")
	if code != 3 {
		t.Fatalf("env should override file: %d", code)
	}
	code, _, _ = e.paEnv(map[string]string{"XDG_CONFIG_HOME": e.config, "PA_TOKEN": "pa_bad"}, "", "whoami", "--token", e.token)
	if code != 0 {
		t.Fatalf("flag should override env: %d", code)
	}

	e.pub("pg", filepath.Join(root, "p.md"), "--tag", "x")
	e.pub("pg", filepath.Join(root, "p2.md"))

	if m := e.ok("", "list", "--q", "pg", "--limit", "5"); len(m["pages"].([]any)) != 1 {
		t.Fatalf("list: %v", m)
	}
	if m := e.ok("", "info", "pg"); m["slug"] != "pg" {
		t.Fatalf("info: %v", m)
	}
	if m := e.ok("", "versions", "pg"); len(m["versions"].([]any)) != 2 {
		t.Fatalf("versions: %v", m)
	}
	if code, m := e.js("", "rollback", "pg"); code != 2 {
		t.Fatalf("rollback without --to: %d %v", code, m)
	}
	if m := e.ok("", "rollback", "pg", "--to", "1"); m["number"] != float64(3) {
		t.Fatalf("rollback: %v", m)
	}

	// pull: default out is ./<slug>; refuse non-empty, allow --force.
	dest := filepath.Join(t.TempDir(), "pulled")
	pm := e.ok("", "pull", "pg", "--version", "1", "--out", dest)
	if pm["version"] != float64(1) || pm["slug"] != "pg" {
		t.Fatalf("pull: %v", pm)
	}
	if b, _ := os.ReadFile(filepath.Join(dest, "p.md")); string(b) != "# One\n" {
		t.Fatalf("pulled content %q", b)
	}
	if code, _ := e.js("", "pull", "pg", "--out", dest); code != 2 {
		t.Fatalf("non-empty dir accepted: %d", code)
	}
	e.ok("", "pull", "pg", "--out", dest, "--force")

	// share.
	if m := e.ok("", "share", "pg", "--link"); m["mode"] != "link" || m["secret_url"] == nil {
		t.Fatalf("share link: %v", m)
	}
	old := e.ok("", "share", "pg", "--link")["secret_url"]
	if m := e.ok("", "share", "pg", "--link", "--rotate"); m["secret_url"] == old {
		t.Fatalf("rotate kept the secret url")
	}
	if m := e.ok("secret\n", "share", "pg", "--password-stdin"); m["mode"] != "password" {
		t.Fatalf("share password: %v", m)
	}
	if code, _ := e.js("", "share", "pg"); code != 2 {
		t.Fatalf("share without mode: %d", code)
	}
	if m := e.ok("", "share", "pg", "--public"); m["mode"] != "public" {
		t.Fatalf("share public: %v", m)
	}
	if m := e.ok("", "share", "pg", "--private"); m["mode"] != "private" {
		t.Fatalf("share private: %v", m)
	}

	// expire, tag.
	if m := e.ok("", "expire", "pg", "7d"); m["expires_at"] == nil {
		t.Fatalf("expire: %v", m)
	}
	if m := e.ok("", "expire", "pg", "never"); m["expires_at"] != nil {
		t.Fatalf("expire never: %v", m)
	}
	m := e.ok("", "tag", "pg", "--add", "y", "--add", "z", "--rm", "x")
	if got, _ := json.Marshal(m["tags"]); string(got) != `["y","z"]` {
		t.Fatalf("tags: %s", got)
	}

	// open: URL is always printed.
	var opened string
	orig := openURL
	openURL = func(u string) error { opened = u; return nil }
	t.Cleanup(func() { openURL = orig })
	if m := e.ok("", "open", "pg"); m["url"] != "https://pa.example/page/pg" || opened != m["url"] {
		t.Fatalf("open: %v (opened %q)", m, opened)
	}
	if m := e.ok("", "open", "pg", "-v", "1"); m["url"] != "https://pa.example/page/pg?v=1" || opened != m["url"] {
		t.Fatalf("open -v: %v (opened %q)", m, opened)
	}

	// trash lifecycle.
	if code, m := e.js("", "purge", "pg"); code != 5 {
		t.Fatalf("purge of a live page: %d %v", code, m)
	}
	if m := e.ok("", "rm", "pg"); m["trashed_at"] == nil {
		t.Fatalf("rm: %v", m)
	}
	if m := e.ok("", "list", "--trash"); len(m["pages"].([]any)) != 1 {
		t.Fatalf("list --trash: %v", m)
	}
	if m := e.ok("", "restore", "pg"); m["trashed_at"] != nil {
		t.Fatalf("restore: %v", m)
	}
	e.ok("", "rm", "pg")
	if m := e.ok("", "purge", "pg"); m["purged"] != true || m["slug"] != "pg" {
		t.Fatalf("purge: %v", m)
	}
	if code, _ := e.js("", "info", "pg"); code != 4 {
		t.Fatalf("purged page still there: %d", code)
	}
}

func TestExtractRejectsUnsafePaths(t *testing.T) {
	arc, err := pack(t.TempDir())
	if err == nil || arc != nil {
		t.Fatal("empty dir should not pack")
	}
	if _, err := extract([]byte("not gzip"), t.TempDir()); err == nil {
		t.Fatal("bad archive accepted")
	}
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	_ = tw.WriteHeader(&tar.Header{Name: "../evil", Mode: 0o644, Size: 1, Typeflag: tar.TypeReg})
	_, _ = tw.Write([]byte("x"))
	_ = tw.Close()
	_ = gz.Close()
	parent := t.TempDir()
	if _, err := extract(buf.Bytes(), filepath.Join(parent, "out")); err == nil {
		t.Fatal("unsafe path accepted")
	}
	if _, err := os.Stat(filepath.Join(parent, "evil")); err == nil {
		t.Fatal("file escaped the output dir")
	}
}
