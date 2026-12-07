package cli

import (
	"path/filepath"
	"testing"
)

func TestStatsAndShareExpire(t *testing.T) {
	e := newEnv(t)
	root := t.TempDir()
	write(t, filepath.Join(root, "p.md"), "# One\n")
	e.ok("", "publish", filepath.Join(root, "p.md"), "--slug", "pg")

	m := e.ok("", "stats", "pg", "--days", "7")
	if m["total"] != float64(0) || m["views_7d"] != float64(0) || m["views_30d"] != float64(0) {
		t.Errorf("stats: %v", m)
	}
	if days, ok := m["days"].([]any); !ok || len(days) != 0 {
		t.Errorf("stats days: %v", m["days"])
	}
	if code, _ := e.js("", "stats", "pg", "--days", "999"); code != 2 {
		t.Errorf("--days 999: exit %d", code)
	}
	if code, _ := e.js("", "stats", "nope"); code != 4 {
		t.Errorf("missing page: exit %d", code)
	}

	m = e.ok("", "share", "pg", "--link", "--expire", "7d")
	if m["mode"] != "link" || m["share_expires_at"] == nil {
		t.Errorf("share --link --expire 7d: %v", m)
	}
	m = e.ok("", "share", "pg", "--link", "--expire", "never")
	if m["share_expires_at"] != nil {
		t.Errorf("--expire never kept the expiry: %v", m)
	}
	if code, _ := e.js("", "share", "pg", "--public", "--expire", "7d"); code != 2 {
		t.Errorf("--expire without --link: exit %d", code)
	}
}
