package cli

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFiles(t *testing.T) {
	e := newEnv(t)
	root := t.TempDir()
	write(t, filepath.Join(root, "p.md"), "# One\n")
	e.pub("pg", filepath.Join(root, "p.md"))
	write(t, filepath.Join(root, "rec.webm"), "audio-bytes")

	if m := e.ok("", "files", "pg", "put", filepath.Join(root, "rec.webm")); m["name"] != "rec.webm" || m["content_type"] != "video/webm" {
		t.Fatalf("put: %v", m)
	}
	e.ok("", "files", "pg", "put", filepath.Join(root, "rec.webm"), "--name", "second.bin")
	m := e.ok("", "files", "pg", "list")
	if n := len(m["files"].([]any)); n != 2 || m["bytes"] != float64(22) {
		t.Fatalf("list: %v", m)
	}

	out := filepath.Join(root, "out")
	m = e.ok("", "files", "pg", "get", "rec.webm", "--out", out)
	got := m["files"].([]any)[0].(map[string]any)
	if b, err := os.ReadFile(filepath.Join(out, "rec.webm")); err != nil || string(b) != "audio-bytes" || got["path"] != filepath.Join(out, "rec.webm") {
		t.Fatalf("get: %v %q %v", m, b, err)
	}
	if code, _ := e.js("", "files", "pg", "get", "rec.webm", "--out", out); code != 2 {
		t.Errorf("get over an existing file: exit %d", code)
	}
	if m = e.ok("", "files", "pg", "get", "--all", "--force", "--out", out); len(m["files"].([]any)) != 2 {
		t.Errorf("get --all: %v", m)
	}
	if _, err := os.Stat(filepath.Join(out, "second.bin")); err != nil {
		t.Errorf("second.bin: %v", err)
	}

	// limits (D46)
	if m = e.ok("", "files", "pg", "limit"); m["max_file_mb"] != float64(1) || m["custom_file_limit"] != false {
		t.Errorf("limit show: %v", m)
	}
	if m = e.ok("", "files", "pg", "limit", "--file-mb", "8", "--page-mb", "40"); m["max_file_mb"] != float64(8) || m["max_page_mb"] != float64(40) {
		t.Errorf("limit set: %v", m)
	}
	if m = e.ok("", "files", "pg", "limit", "--file-mb", "default"); m["max_file_mb"] != float64(1) || m["max_page_mb"] != float64(40) {
		t.Errorf("limit default: %v", m)
	}

	if m = e.ok("", "files", "pg", "rm", "second.bin"); m["deleted"] != true {
		t.Errorf("rm: %v", m)
	}
	if m = e.ok("", "files", "pg", "clear"); m["cleared"] != true {
		t.Errorf("clear: %v", m)
	}
	if n := len(e.ok("", "files", "pg", "list")["files"].([]any)); n != 0 {
		t.Errorf("after clear: %d", n)
	}

	for name, c := range map[string]struct {
		args []string
		want int
	}{
		"missing file":  {[]string{"files", "pg", "get", "nope", "--out", out}, 4},
		"unknown sub":   {[]string{"files", "pg", "zap"}, 2},
		"no sub":        {[]string{"files", "pg"}, 2},
		"get no name":   {[]string{"files", "pg", "get"}, 2},
		"bad name":      {[]string{"files", "pg", "get", "../x"}, 2},
		"bad limit":     {[]string{"files", "pg", "limit", "--file-mb", "lots"}, 2},
		"bad put name":  {[]string{"files", "pg", "put", filepath.Join(root, "rec.webm"), "--name", "a b"}, 6},
		"put no file":   {[]string{"files", "pg", "put", filepath.Join(root, "nope")}, 2},
		"missing page":  {[]string{"files", "nopage", "list"}, 4},
		"allow unknown": {[]string{"allow", "pg", "usb"}, 6},
		"allow mixed":   {[]string{"allow", "pg", "none", "microphone"}, 2},
	} {
		if code, _ := e.js("", c.args...); code != c.want {
			t.Errorf("%s: exit %d, want %d", name, code, c.want)
		}
	}
}

func TestAllow(t *testing.T) {
	e := newEnv(t)
	root := t.TempDir()
	write(t, filepath.Join(root, "p.md"), "# One\n")
	m := e.pub("pg", filepath.Join(root, "p.md"), "--allow", "microphone", "--file-mb", "9")
	if l, _ := m["allow"].([]any); len(l) != 1 || l[0] != "microphone" || m["files"].(map[string]any)["max_file_mb"] != float64(9) {
		t.Fatalf("publish --allow: %v", m)
	}
	if m = e.ok("", "allow", "pg"); len(m["allow"].([]any)) != 1 {
		t.Errorf("show: %v", m)
	}
	if m = e.ok("", "allow", "pg", "none"); len(m["allow"].([]any)) != 0 {
		t.Errorf("none: %v", m)
	}
	if m = e.ok("", "allow", "pg", "microphone"); len(m["allow"].([]any)) != 1 {
		t.Errorf("set: %v", m)
	}
	// Publishing again without --allow keeps the permission.
	if m = e.pub("pg", filepath.Join(root, "p.md")); len(m["allow"].([]any)) != 1 {
		t.Errorf("republish: %v", m)
	}
	if m = e.pub("pg", filepath.Join(root, "p.md"), "--allow", "none"); len(m["allow"].([]any)) != 0 {
		t.Errorf("republish --allow none: %v", m)
	}
}
