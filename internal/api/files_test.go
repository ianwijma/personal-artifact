package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestStoredFiles(t *testing.T) {
	e := newEnv(t)
	if code, m := e.publish(map[string]any{"slug": "f"}, targz(t, map[string]string{"index.html": helloHTML})); code != 201 {
		t.Fatalf("%d %v", code, m)
	}
	put := func(name string, body []byte, ctype string) (int, map[string]any) {
		code, b := e.do("PUT", "/api/v1/pages/f/files/"+name, bytes.NewReader(body), ctype, nil)
		m := map[string]any{}
		_ = json.Unmarshal(b, &m)
		return code, m
	}
	audio := []byte("\x1aE\xdf\xa3 not really webm")
	if code, m := put("rec-1.webm", audio, "audio/webm;codecs=opus"); code != 200 || m["name"] != "rec-1.webm" || m["size"] != float64(len(audio)) || m["content_type"] != "audio/webm; codecs=opus" {
		t.Fatalf("put: %d %v", code, m)
	}
	put("note.txt", []byte("hi"), "")

	code, m := e.json("GET", "/api/v1/pages/f/files", nil)
	files, _ := m["files"].([]any)
	if code != 200 || len(files) != 2 || m["count"] != float64(2) || m["bytes"] != float64(len(audio)+2) ||
		m["max_file_mb"] != float64(1) || m["max_page_mb"] != float64(2) || m["custom_file_limit"] != false {
		t.Fatalf("list: %d %v", code, m)
	}

	// The bytes come back as a download that is never rendered on this origin.
	var hdr http.Header
	code, b := e.do("GET", "/api/v1/pages/f/files/rec-1.webm", nil, "", nil)
	if code != 200 || !bytes.Equal(b, audio) {
		t.Fatalf("get: %d %q", code, b)
	}
	req, _ := http.NewRequest("GET", e.srv.URL+"/api/v1/pages/f/files/rec-1.webm", nil)
	req.Header.Set("Authorization", "Bearer "+e.token)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	hdr = res.Header
	if hdr.Get("Content-Disposition") != `attachment; filename="rec-1.webm"` || !strings.HasPrefix(hdr.Get("Content-Security-Policy"), "sandbox") ||
		hdr.Get("X-Content-Type-Options") != "nosniff" || hdr.Get("Content-Type") != "audio/webm; codecs=opus" {
		t.Errorf("download headers: %v", hdr)
	}

	// rules
	if code, m := put("../x", []byte("1"), ""); code != 404 && errCode(m) != "invalid_name" {
		t.Errorf("path name: %d %v", code, m)
	}
	if code, m := put(".hidden", []byte("1"), ""); code != 422 || errCode(m) != "invalid_name" {
		t.Errorf("dot name: %d %v", code, m)
	}
	if code, m := put("empty", nil, ""); code != 422 {
		t.Errorf("empty: %d %v", code, m)
	}
	big := bytes.Repeat([]byte("x"), 1<<20+1)
	if code, m := put("big", big, ""); code != 413 || errCode(m) != "quota_exceeded" {
		t.Errorf("too big: %d %v", code, m)
	}
	// page quota: 2 MB in total
	full := big[:1<<20]
	if code, m := put("one", full, ""); code != 200 {
		t.Fatalf("one: %d %v", code, m)
	}
	if code, m := put("two", full, ""); code != 413 || errCode(m) != "quota_exceeded" {
		t.Errorf("quota: %d %v", code, m)
	}

	// per-page limits (D46)
	if code, m := e.json("PATCH", "/api/v1/pages/f", map[string]any{"files_max_file_mb": 3, "files_max_page_mb": 10}); code != 200 ||
		m["files"].(map[string]any)["max_file_mb"] != float64(3) || m["files"].(map[string]any)["custom_page_limit"] != true {
		t.Fatalf("limits: %d %v", code, m)
	}
	if code, m := put("big", big, ""); code != 200 {
		t.Errorf("big after raise: %d %v", code, m)
	}
	if code, m := e.json("PATCH", "/api/v1/pages/f", map[string]any{"files_max_file_mb": nil}); code != 200 ||
		m["files"].(map[string]any)["max_file_mb"] != float64(1) || m["files"].(map[string]any)["custom_file_limit"] != false ||
		m["files"].(map[string]any)["max_page_mb"] != float64(10) {
		t.Fatalf("limit back to default: %d %v", code, m)
	}
	for _, bad := range []any{0, -1, 1.5, "5", 999999999} {
		if code, m := e.json("PATCH", "/api/v1/pages/f", map[string]any{"files_max_page_mb": bad}); code != 422 || errCode(m) != "invalid_limit" {
			t.Errorf("bad limit %v: %d %v", bad, code, m)
		}
	}

	if code, _ := e.json("DELETE", "/api/v1/pages/f/files/note.txt", nil); code != 204 {
		t.Errorf("delete: %d", code)
	}
	if code, _ := e.json("GET", "/api/v1/pages/f/files/note.txt", nil); code != 404 {
		t.Errorf("get deleted: %d", code)
	}
	if code, _ := e.json("DELETE", "/api/v1/pages/f/files", nil); code != 204 {
		t.Errorf("clear: %d", code)
	}
	if _, m = e.json("GET", "/api/v1/pages/f/files", nil); len(m["files"].([]any)) != 0 || m["bytes"] != float64(0) {
		t.Errorf("after clear: %v", m)
	}
	if code, _ := e.json("GET", "/api/v1/pages/nope/files", nil); code != 404 {
		t.Errorf("missing page: %d", code)
	}
}

func TestAllowAndSizes(t *testing.T) {
	e := newEnv(t)
	arch := targz(t, map[string]string{"index.html": helloHTML, "app.js": "1"})
	code, m := e.publish(map[string]any{"slug": "a", "allow": []string{"files"}, "files_max_file_mb": 7}, arch)
	if code != 201 || len(m["allow"].([]any)) != 1 || m["files"].(map[string]any)["max_file_mb"] != float64(7) ||
		m["size_bytes"] != float64(len(helloHTML)+1) {
		t.Fatalf("publish: %d %v", code, m)
	}
	// Publishing again without the fields keeps them; no new version.
	if code, m = e.publish(map[string]any{"slug": "a"}, arch); code != 200 || len(m["allow"].([]any)) != 1 || m["version"] != float64(1) {
		t.Fatalf("republish: %d %v", code, m)
	}
	// A settings-only change makes no new version.
	if code, m = e.publish(map[string]any{"slug": "a", "allow": []string{}}, arch); code != 200 || len(m["allow"].([]any)) != 0 || m["version"] != float64(1) {
		t.Fatalf("clear allow: %d %v", code, m)
	}
	if code, m = e.json("PATCH", "/api/v1/pages/a", map[string]any{"allow": []string{"files", "files"}}); code != 200 || len(m["allow"].([]any)) != 1 {
		t.Fatalf("patch allow: %d %v", code, m)
	}
	if code, m = e.json("PATCH", "/api/v1/pages/a", map[string]any{"allow": []string{"camera"}}); code != 422 || errCode(m) != "invalid_allow" {
		t.Errorf("unknown permission: %d %v", code, m)
	}
	if code, m = e.publish(map[string]any{"allow": []string{"usb"}}, arch); code != 422 || errCode(m) != "invalid_allow" {
		t.Errorf("publish unknown permission: %d %v", code, m)
	}

	// published files of a version (file explorer)
	code, m = e.json("GET", "/api/v1/pages/a/versions/current/files", nil)
	files, _ := m["files"].([]any)
	if code != 200 || len(files) != 2 || m["version"] != float64(1) || m["entry"] != "index.html" || m["size_bytes"] != float64(len(helloHTML)+1) {
		t.Fatalf("version files: %d %v", code, m)
	}
	if code, _ = e.json("GET", "/api/v1/pages/a/versions/9/files", nil); code != 404 {
		t.Errorf("missing version: %d", code)
	}

	// A second version that shares index.html: the shared file counts once.
	code, m = e.publish(map[string]any{"slug": "a"}, targz(t, map[string]string{"index.html": helloHTML, "app.js": "22"}))
	if code != 201 || m["version"] != float64(2) || m["size_bytes"] != float64(len(helloHTML)+2) ||
		m["versions_bytes"] != float64(len(helloHTML)+3) {
		t.Errorf("all versions size: %d %v", code, m)
	}
}
