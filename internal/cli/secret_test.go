package cli

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestSecret(t *testing.T) {
	e := newEnv(t)
	root := t.TempDir()
	write(t, filepath.Join(root, "p.md"), "# One\n")
	e.ok("", "publish", filepath.Join(root, "p.md"), "--slug", "pg")

	const val = "sk-cli-secret-1234"
	code, out, errOut := e.pa(val+"\n", "--json", "secret", "set", "gh", "--upstream", "https://api.example.com/v1",
		"--header", "Authorization: Bearer {{value}}", "--value-stdin")
	if code != 0 || strings.Contains(out+errOut, val) {
		t.Fatalf("set: %d %s %s", code, out, errOut)
	}
	m := e.ok("", "secret", "list")
	list, _ := m["secrets"].([]any)
	if len(list) != 1 {
		t.Fatalf("list: %v", m)
	}
	s := list[0].(map[string]any)
	if s["name"] != "gh" || s["inject_kind"] != "header" || s["inject_name"] != "Authorization" || s["inject_template"] != "Bearer {{value}}" {
		t.Errorf("metadata: %v", s)
	}
	if _, has := s["value"]; has {
		t.Error("list has a value field")
	}
	if _, human, _ := e.pa("", "secret", "list"); strings.Contains(human, val) || !strings.Contains(human, "gh") {
		t.Errorf("human list: %q", human)
	}

	if m = e.ok("", "secret", "attach", "gh", "pg"); len(m["pages"].([]any)) != 1 {
		t.Errorf("attach: %v", m)
	}
	if m = e.ok("", "secret", "detach", "gh", "pg"); len(m["pages"].([]any)) != 0 {
		t.Errorf("detach: %v", m)
	}
	// Update the settings, keep the value; query injection.
	if m = e.ok("", "secret", "set", "gh", "--upstream", "https://api.example.com", "--query", "key", "--rate", "5"); m["inject_kind"] != "query" || m["rate_per_min"] != float64(5) {
		t.Errorf("update: %v", m)
	}
	if m = e.ok("", "secret", "rm", "gh"); m["deleted"] != true {
		t.Errorf("rm: %v", m)
	}

	for name, c := range map[string]struct {
		stdin string
		args  []string
		want  int
	}{
		"no inject":     {"v", []string{"secret", "set", "x", "--upstream", "https://a.example", "--value-stdin"}, 2},
		"no upstream":   {"v", []string{"secret", "set", "x", "--query", "k", "--value-stdin"}, 2},
		"bad header":    {"v", []string{"secret", "set", "x", "--upstream", "https://a.example", "--header", "nocolon", "--value-stdin"}, 2},
		"new, no value": {"", []string{"secret", "set", "x", "--upstream", "https://a.example", "--query", "k"}, 6},
		"http upstream": {"v", []string{"secret", "set", "x", "--upstream", "http://a.example", "--query", "k", "--value-stdin"}, 6},
		"rm missing":    {"", []string{"secret", "rm", "nope"}, 4},
		"unknown":       {"", []string{"secret", "zap"}, 2},
		"attach args":   {"", []string{"secret", "attach", "gh"}, 2},
	} {
		if code, _ := e.js(c.stdin, c.args...); code != c.want {
			t.Errorf("%s: exit %d, want %d", name, code, c.want)
		}
	}
}
