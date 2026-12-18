package content

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ianwijma/personal-artifact/internal/config"
	"github.com/ianwijma/personal-artifact/internal/db"
	"github.com/ianwijma/personal-artifact/internal/runtime"
)

func (e *env) pa(method, path, token, body, ctype string) (*httptest.ResponseRecorder, map[string]any) {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "PA-Page "+token)
	}
	if ctype != "" {
		req.Header.Set("Content-Type", ctype)
	}
	e.h.ServeHTTP(rec, req)
	if rec.Header().Get("Access-Control-Allow-Origin") != "*" {
		e.t.Errorf("%s %s: no CORS header", method, path)
	}
	m := map[string]any{}
	_ = json.Unmarshal(rec.Body.Bytes(), &m)
	return rec, m
}

// allow turns server features on for a page (D47).
func (e *env) allow(p db.Page, features string) {
	e.t.Helper()
	if err := e.db.UpdatePage(e.t.Context(), p.ID, db.PagePatch{Allow: &features}); err != nil {
		e.t.Fatal(err)
	}
}

// A page stores files with its page token; it cannot read them back (D45).
func TestPageFileStore(t *testing.T) {
	e := newEnv(t, func(c *config.Config) {
		c.Runtime, c.PageTokenTTL = true, time.Hour
		c.FilesMaxFileMB, c.FilesMaxMBPage = 1, 1
	})
	p := e.seed("pub", db.SharePublic, map[string]string{"index.html": "<head></head>"})
	other := e.seed("other", db.SharePublic, map[string]string{"index.html": "<head></head>"})
	tok := e.pageToken(p, runtime.KindPublic)

	// off by default (D47): the owner turns file storage on per page
	if rec, m := e.pa("PUT", "/_pa/files/pub/a.webm", tok, "x", "audio/webm"); rec.Code != 403 || m["error"].(map[string]any)["code"] != "not_enabled" {
		t.Fatalf("off by default: %d %v", rec.Code, m)
	}
	e.allow(p, db.PermFiles)

	if rec, _ := e.pa("PUT", "/_pa/files/pub/a.webm", "", "x", "audio/webm"); rec.Code != 401 {
		t.Errorf("no token: %d", rec.Code)
	}
	if rec, _ := e.pa("PUT", "/_pa/files/pub/a.webm", e.pageToken(other, runtime.KindPublic), "x", "audio/webm"); rec.Code != 401 {
		t.Errorf("token of another page: %d", rec.Code)
	}
	if rec := e.do("OPTIONS", "/_pa/files/pub/a.webm"); rec.Code != 204 || !strings.Contains(rec.Header().Get("Access-Control-Allow-Methods"), "PUT") {
		t.Errorf("preflight: %d %v", rec.Code, rec.Header())
	}

	rec, m := e.pa("PUT", "/_pa/files/pub/a.webm", tok, "audio-bytes", "audio/webm;codecs=opus")
	if rec.Code != 200 || m["name"] != "a.webm" || m["size"] != float64(11) || m["content_type"] != "audio/webm; codecs=opus" {
		t.Fatalf("put: %d %v", rec.Code, m)
	}
	f, err := e.db.GetPageFile(t.Context(), p.ID, "a.webm")
	if err != nil || f.Size != 11 {
		t.Fatalf("row: %+v %v", f, err)
	}
	// write only: no read, list or delete for page code
	for _, method := range []string{"GET", "DELETE", "POST"} {
		if rec, _ := e.pa(method, "/_pa/files/pub/a.webm", tok, "", ""); rec.Code != 405 {
			t.Errorf("%s: %d", method, rec.Code)
		}
	}
	if rec := e.do("GET", "/_pa/files/pub"); rec.Code != 404 {
		t.Errorf("list route: %d", rec.Code)
	}
	if rec, m := e.pa("PUT", "/_pa/files/pub/bad%20name", tok, "x", ""); rec.Code != 422 || m["error"].(map[string]any)["code"] != "invalid_name" {
		t.Errorf("bad name: %d %v", rec.Code, m)
	}
	if rec, m := e.pa("PUT", "/_pa/files/pub/big", tok, strings.Repeat("x", 1<<20+1), ""); rec.Code != 413 || m["error"].(map[string]any)["code"] != "quota_exceeded" {
		t.Errorf("too big: %d %v", rec.Code, m)
	}
	// the page's own limit wins over the server default
	two := int64(2)
	if err := e.db.UpdatePage(t.Context(), p.ID, db.PagePatch{FilesMaxFileMB: &two, FilesMaxPageMB: &two}); err != nil {
		t.Fatal(err)
	}
	if rec, m := e.pa("PUT", "/_pa/files/pub/big", tok, strings.Repeat("x", 1<<20+1), ""); rec.Code != 200 {
		t.Errorf("big with page limit: %d %v", rec.Code, m)
	}
}

// Replacing a file over and over leaves old blobs on disk until blob GC, so a
// page takes at most twice its page limit in upload bytes per hour.
func TestPageFileWriteBudget(t *testing.T) {
	e := newEnv(t, func(c *config.Config) {
		c.Runtime, c.PageTokenTTL = true, time.Hour
		c.FilesMaxFileMB, c.FilesMaxMBPage = 1, 1
	})
	p := e.seed("pub", db.SharePublic, map[string]string{"index.html": "<head></head>"})
	e.allow(p, db.PermFiles)
	tok := e.pageToken(p, runtime.KindPublic)
	for i, want := range []int{200, 200, 429, 429} {
		body := strings.Repeat(string(rune('a'+i)), 1<<20) // new content each time
		if rec, m := e.pa("PUT", "/_pa/files/pub/same", tok, body, ""); rec.Code != want {
			t.Fatalf("write %d: %d, want %d (%v)", i+1, rec.Code, want, m)
		}
	}
}

// The shell asks /_pa/app whether a call really comes from this page (D43).
func TestAppPermissions(t *testing.T) {
	e := newEnv(t, func(c *config.Config) { c.Runtime, c.PageTokenTTL = true, time.Hour })
	p := e.seed("pub", db.SharePublic, map[string]string{"index.html": "<head></head>"})
	tok := e.pageToken(p, runtime.KindPublic)

	if rec, _ := e.pa("GET", "/_pa/app/pub", "", "", ""); rec.Code != 401 {
		t.Errorf("no token: %d", rec.Code)
	}
	rec, m := e.pa("GET", "/_pa/app/pub", tok, "", "")
	if rec.Code != 200 || len(m["allow"].([]any)) != 0 {
		t.Fatalf("default: %d %v", rec.Code, m)
	}
	e.allow(p, db.PermFiles)
	_, m = e.pa("GET", "/_pa/app/pub", tok, "", "")
	if l, _ := m["allow"].([]any); len(l) != 1 || l[0] != "files" {
		t.Fatalf("allowed: %v", m)
	}
	if rec, _ := e.pa("POST", "/_pa/app/pub", tok, "", ""); rec.Code != 405 {
		t.Errorf("POST: %d", rec.Code)
	}

	// The page's own frame stays locked: the browser refuses the microphone in
	// an opaque origin, the shell records instead.
	h := e.get("/embed/pub/").Header()
	if got := h.Get("Permissions-Policy"); !strings.Contains(got, "microphone=()") {
		t.Errorf("Permissions-Policy = %q", got)
	}
	// Shell: Files is an owner action; the recording pill is there for everyone.
	owner := e.get("/page/pub", e.owner).Body.String()
	viewer := e.get("/page/pub").Body.String()
	if !strings.Contains(owner, `id="act-files"`) || !strings.Contains(owner, `id="files-pop"`) || !strings.Contains(owner, `data-do="act-files"`) {
		t.Error("owner shell has no Files action")
	}
	if strings.Contains(viewer, "act-files") || strings.Contains(viewer, "files-pop") {
		t.Error("viewer shell has the Files action")
	}
	if !strings.Contains(viewer, `id="rec"`) || !strings.Contains(viewer, `id="rec-stop"`) {
		t.Error("viewer shell has no recording pill")
	}
}
