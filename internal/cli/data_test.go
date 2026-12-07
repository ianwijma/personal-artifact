package cli

import (
	"path/filepath"
	"testing"
)

func TestData(t *testing.T) {
	e := newEnv(t)
	root := t.TempDir()
	write(t, filepath.Join(root, "p.md"), "# One\n")
	e.ok("", "publish", filepath.Join(root, "p.md"), "--slug", "pg")

	if m := e.ok(`{"a":[1,2]}`, "data", "pg", "set", "cfg", "--value-stdin"); m["key"] != "cfg" {
		t.Fatalf("set: %v", m)
	}
	m := e.ok("", "data", "pg", "get", "cfg")
	if v, _ := m["value"].(map[string]any); v == nil || len(v["a"].([]any)) != 2 {
		t.Fatalf("get: %v", m)
	}
	e.ok("7", "data", "pg", "set", "other", "--value-stdin")
	if n := len(e.ok("", "data", "pg", "list")["items"].([]any)); n != 2 {
		t.Errorf("list: %d", n)
	}
	if n := len(e.ok("", "data", "pg", "list", "--prefix", "cf")["items"].([]any)); n != 1 {
		t.Errorf("list prefix: %d", n)
	}
	if m = e.ok("", "data", "pg", "rm", "other"); m["deleted"] != true {
		t.Errorf("rm: %v", m)
	}
	if m = e.ok("", "data", "pg", "clear"); m["cleared"] != true {
		t.Errorf("clear: %v", m)
	}
	if n := len(e.ok("", "data", "pg", "list")["items"].([]any)); n != 0 {
		t.Errorf("after clear: %d", n)
	}

	for name, c := range map[string]struct {
		stdin string
		args  []string
		want  int
	}{
		"no stdin flag":  {"1", []string{"data", "pg", "set", "k"}, 2},
		"missing key":    {"", []string{"data", "pg", "get", "nope"}, 4},
		"unknown sub":    {"", []string{"data", "pg", "zap"}, 2},
		"no sub":         {"", []string{"data", "pg"}, 2},
		"non-JSON value": {"{nope", []string{"data", "pg", "set", "k", "--value-stdin"}, 6},
		"bad key":        {"1", []string{"data", "pg", "set", "bad key", "--value-stdin"}, 6},
	} {
		if code, _ := e.js(c.stdin, c.args...); code != c.want {
			t.Errorf("%s: exit %d, want %d", name, code, c.want)
		}
	}
}
