package cli

import (
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestComments(t *testing.T) {
	e := newEnv(t)
	root := t.TempDir()
	write(t, filepath.Join(root, "p.md"), "# One\n")
	e.ok("", "publish", filepath.Join(root, "p.md"), "--slug", "pg")

	m := e.ok("note one", "comments", "add", "pg", "--body-stdin")
	if m["author_kind"] != "agent" || m["author_label"] != "laptop" || m["body"] != "note one" || m["state"] != "open" {
		t.Fatalf("add: %v", m)
	}
	id := m["id"].(float64)

	// An anchored comment (made through the API: the CLI only adds page notes).
	req, _ := http.NewRequest("POST", e.srv.URL+"/api/v1/pages/pg/comments",
		strings.NewReader(`{"body":"look","anchor":{"path":"index.html","quote":{"exact":"One","prefix":"","suffix":""}}}`))
	req.Header.Set("Authorization", "Bearer "+e.token)
	req.Header.Set("Content-Type", "application/json")
	if res, err := http.DefaultClient.Do(req); err != nil || res.StatusCode != 201 {
		t.Fatalf("anchored: %v %v", res, err)
	}

	r := e.ok("done", "comments", "reply", itoa(id), "--body-stdin")
	if r["parent_id"] != id {
		t.Errorf("reply: %v", r)
	}

	list := e.ok("", "comments", "pg", "--state", "open")
	cs, _ := list["comments"].([]any)
	if len(cs) != 3 {
		t.Fatalf("list: %v", list)
	}
	for _, c := range cs {
		cm := c.(map[string]any)
		for _, k := range []string{"id", "parent_id", "version", "author_kind", "author_label", "body", "path", "quote", "state", "created_at"} {
			if _, ok := cm[k]; !ok {
				t.Errorf("comment lacks %q: %v", k, cm)
			}
		}
	}
	if q := cs[1].(map[string]any); q["path"] != "index.html" || q["quote"] != "One" {
		t.Errorf("anchored comment path/quote: %v", q)
	}

	if m = e.ok("", "comments", "resolve", itoa(id)); m["state"] != "resolved" {
		t.Errorf("resolve: %v", m)
	}
	if n := len(e.ok("", "comments", "pg", "--state", "open")["comments"].([]any)); n != 1 {
		t.Errorf("open after resolve: %d", n)
	}
	if n := len(e.ok("", "comments", "pg", "--state", "resolved")["comments"].([]any)); n != 2 {
		t.Errorf("resolved list: %d", n)
	}
	if m = e.ok("", "comments", "reopen", itoa(id)); m["state"] != "open" {
		t.Errorf("reopen: %v", m)
	}
	if m = e.ok("", "comments", "rm", itoa(id)); m["deleted"] != true {
		t.Errorf("rm: %v", m)
	}
	if n := len(e.ok("", "comments", "pg")["comments"].([]any)); n != 1 { // reply went with it
		t.Errorf("after rm: %d", n)
	}

	// Exit codes: usage 2, not found 4, invalid 6.
	for name, c := range map[string]struct {
		stdin string
		args  []string
		want  int
	}{
		"no stdin flag": {"x", []string{"comments", "add", "pg"}, 2},
		"empty stdin":   {"", []string{"comments", "add", "pg", "--body-stdin"}, 2},
		"bad id":        {"", []string{"comments", "resolve", "abc"}, 2},
		"bad state":     {"", []string{"comments", "pg", "--state", "x"}, 2},
		"missing page":  {"", []string{"comments", "nope"}, 4},
		"missing id":    {"", []string{"comments", "rm", "999"}, 4},
		"reply missing": {"x", []string{"comments", "reply", "999", "--body-stdin"}, 4},
		"huge body":     {strings.Repeat("a", 10<<10+1), []string{"comments", "add", "pg", "--body-stdin"}, 6},
	} {
		if code, _ := e.js(c.stdin, c.args...); code != c.want {
			t.Errorf("%s: exit %d, want %d", name, code, c.want)
		}
	}
}

func TestShareCommentsFlag(t *testing.T) {
	e := newEnv(t)
	root := t.TempDir()
	write(t, filepath.Join(root, "p.md"), "# One\n")
	e.ok("", "publish", filepath.Join(root, "p.md"), "--slug", "pg")
	e.ok("", "share", "pg", "--link")

	m := e.ok("", "share", "pg", "--comments", "on")
	if m["viewer_comments"] != true || m["mode"] != "link" || m["secret_url"] == nil {
		t.Errorf("--comments on keeps the mode: %v", m)
	}
	if m = e.ok("", "share", "pg", "--public", "--comments", "off"); m["viewer_comments"] != false || m["mode"] != "public" {
		t.Errorf("--public --comments off: %v", m)
	}
	if code, _ := e.js("", "share", "pg", "--comments", "maybe"); code != 2 {
		t.Errorf("bad value: exit %d", code)
	}
	if code, _ := e.js("", "share", "pg"); code != 2 {
		t.Errorf("nothing to do: exit %d", code)
	}
}

func itoa(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }
