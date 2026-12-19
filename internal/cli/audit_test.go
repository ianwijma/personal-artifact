package cli

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestAudit(t *testing.T) {
	e := newEnv(t)
	p := filepath.Join(t.TempDir(), "p.html")
	write(t, p, "<html><head><title>A</title></head><body>a</body></html>")
	e.pub("au", p)
	e.pub("other", p)
	e.ok("", "share", "au", "--public")

	m := e.ok("", "audit", "au")
	entries, _ := m["entries"].([]any)
	if len(entries) != 2 {
		t.Fatalf("entries: %v", m)
	}
	first := entries[0].(map[string]any)
	if first["action"] != "page.share" || first["actor"] != "token:laptop" || first["summary"] != "share_mode private→public" {
		t.Fatalf("first: %v", first)
	}
	if m = e.ok("", "audit", "--limit", "1"); len(m["entries"].([]any)) != 1 || m["next_before"] == nil {
		t.Fatalf("limit: %v", m)
	}

	code, out, _ := e.pa("", "audit", "au")
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if code != 0 || len(lines) != 2 || !strings.Contains(lines[0], "page.share") || !strings.Contains(lines[0], "private→public") {
		t.Fatalf("plain: %d %q", code, out)
	}
	if code, _ := e.js("", "audit", "a", "b"); code != 2 {
		t.Errorf("two args: exit %d", code)
	}
}
