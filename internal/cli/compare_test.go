package cli

import (
	"path/filepath"
	"testing"
)

func TestCompareAndExport(t *testing.T) {
	e := newEnv(t)
	root := t.TempDir()
	p := filepath.Join(root, "p.html")
	write(t, p, "<html><body><p>one two</p></body></html>")
	e.ok("", "publish", p, "--slug", "pg")
	write(t, p, "<html><body><p>one two three</p></body></html>")
	e.ok("", "publish", p, "--slug", "pg")

	var opened string
	orig := openURL
	openURL = func(u string) error { opened = u; return nil }
	t.Cleanup(func() { openURL = orig })

	m := e.ok("", "compare", "pg", "1", "2", "--open")
	if m["added_words"] != float64(1) || m["url"] != "https://pa.example/page/pg@1~2/" || opened != m["url"] {
		t.Fatalf("compare: %v (opened %q)", m, opened)
	}
	if code, _ := e.js("", "compare", "pg", "1", "x"); code != 2 {
		t.Errorf("bad version: exit %d", code)
	}
	if code, _ := e.js("", "compare", "pg", "1", "9"); code != 4 {
		t.Errorf("unknown version: exit %d", code)
	}

	m = e.ok("", "export", "pg")
	if m["url"] != "https://pa.example/page/pg/?_pa=print" || opened != m["url"] {
		t.Fatalf("export: %v (opened %q)", m, opened)
	}
	if m = e.ok("", "export", "pg", "--version", "1"); m["url"] != "https://pa.example/page/pg@1/?_pa=print" {
		t.Fatalf("export --version: %v", m)
	}
}
