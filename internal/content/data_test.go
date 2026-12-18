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

func (e *env) data(method, path, token, body string, hdr ...string) (*httptest.ResponseRecorder, map[string]any) {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(method, "/_pa/data/"+path, strings.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "PA-Page "+token)
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	e.h.ServeHTTP(rec, req)
	if rec.Header().Get("Access-Control-Allow-Origin") != "*" {
		e.t.Errorf("%s %s: no CORS header", method, path)
	}
	m := map[string]any{}
	_ = json.Unmarshal(rec.Body.Bytes(), &m)
	return rec, m
}

func TestDataStore(t *testing.T) {
	e := newEnv(t, func(c *config.Config) {
		c.Runtime, c.PageTokenTTL = true, time.Hour
		c.DataMaxValKB, c.DataMaxKBPage = 1, 1
	})
	p := e.seed("pub", db.SharePublic, map[string]string{"index.html": "<head></head>"})
	tok := e.pageToken(p, runtime.KindPublic)

	// off by default (D47): the owner turns the data store on per page
	if rec, m := e.data("GET", "pub/a", tok, ""); rec.Code != 403 || m["error"].(map[string]any)["code"] != "not_enabled" {
		t.Fatalf("off by default: %d %v", rec.Code, m)
	}
	e.allow(p, db.PermData)

	// token required
	if rec, _ := e.data("GET", "pub/a", "", ""); rec.Code != 401 {
		t.Errorf("no token: %d", rec.Code)
	}
	if rec, _ := e.data("GET", "pub", "junk", ""); rec.Code != 401 {
		t.Errorf("bad token: %d", rec.Code)
	}
	// preflight
	if rec := e.do("OPTIONS", "/_pa/data/pub/a"); rec.Code != 204 || !strings.Contains(rec.Header().Get("Access-Control-Allow-Headers"), "If-Match") {
		t.Errorf("preflight: %d %v", rec.Code, rec.Header())
	}

	// round trip
	rec, m := e.data("PUT", "pub/todo:1", tok, `{"done":true}`)
	if rec.Code != 200 || rec.Header().Get("ETag") == "" {
		t.Fatalf("put: %d %v", rec.Code, m)
	}
	etag := rec.Header().Get("ETag")
	rec, m = e.data("GET", "pub/todo:1", tok, "")
	if rec.Code != 200 || m["value"].(map[string]any)["done"] != true {
		t.Fatalf("get: %d %v", rec.Code, m)
	}
	// list by prefix
	e.data("PUT", "pub/other", tok, `1`)
	_, m = e.data("GET", "pub?prefix=todo", tok, "")
	if items, _ := m["items"].([]any); len(items) != 1 {
		t.Errorf("list prefix: %v", m)
	}
	// If-Match
	if rec, _ := e.data("PUT", "pub/todo:1", tok, `2`, "If-Match", `"99"`); rec.Code != 412 {
		t.Errorf("stale if-match: %d", rec.Code)
	}
	rec, _ = e.data("PUT", "pub/todo:1", tok, `2`, "If-Match", etag)
	if rec.Code != 200 {
		t.Errorf("good if-match: %d", rec.Code)
	}
	// a second write in the same second gets a new ETag; the old one is stale
	if rec.Header().Get("ETag") == etag {
		t.Errorf("same-second write kept ETag %s", etag)
	}
	if rec, _ := e.data("PUT", "pub/todo:1", tok, `3`, "If-Match", etag); rec.Code != 412 {
		t.Errorf("stale if-match after same-second write: %d", rec.Code)
	}
	if rec, _ := e.data("DELETE", "pub/todo:1", tok, "", "If-Match", etag); rec.Code != 412 {
		t.Errorf("stale delete if-match: %d", rec.Code)
	}
	// key rules
	if rec, _ := e.data("PUT", "pub/bad%20key", tok, `1`); rec.Code != 422 {
		t.Errorf("bad key: %d", rec.Code)
	}
	if rec, _ := e.data("PUT", "pub/"+strings.Repeat("k", 129), tok, `1`); rec.Code != 422 {
		t.Errorf("long key: %d", rec.Code)
	}
	if rec, _ := e.data("PUT", "pub/notjson", tok, `{nope`); rec.Code != 422 {
		t.Errorf("non-JSON: %d", rec.Code)
	}
	// value size (limit 1 KB) and page quota (limit 1 KB)
	big := `"` + strings.Repeat("x", 1100) + `"`
	if rec, m := e.data("PUT", "pub/big", tok, big); rec.Code != 413 || m["error"].(map[string]any)["code"] != "quota_exceeded" {
		t.Errorf("value too big: %d %v", rec.Code, m)
	}
	mid := `"` + strings.Repeat("x", 980) + `"`
	if rec, _ := e.data("PUT", "pub/m1", tok, mid); rec.Code != 200 {
		t.Errorf("m1: %d", rec.Code)
	}
	if rec, m := e.data("PUT", "pub/m2", tok, mid); rec.Code != 413 || m["error"].(map[string]any)["code"] != "quota_exceeded" {
		t.Errorf("page quota: %d %v", rec.Code, m)
	}
	// delete
	if rec, _ := e.data("DELETE", "pub/m1", tok, ""); rec.Code != 204 {
		t.Errorf("delete: %d", rec.Code)
	}
	if rec, _ := e.data("GET", "pub/m1", tok, ""); rec.Code != 404 {
		t.Errorf("get deleted: %d", rec.Code)
	}
	// optional=1 (runtime get): missing key is 204, not 404
	if rec, _ := e.data("GET", "pub/m1?optional=1", tok, ""); rec.Code != 204 {
		t.Errorf("optional get missing: %d", rec.Code)
	}
	// token of another page is rejected
	other := e.seed("other", db.SharePublic, map[string]string{"index.html": "x"})
	if rec, _ := e.data("GET", "pub/todo:1", e.pageToken(other, runtime.KindPublic), ""); rec.Code != 401 {
		t.Errorf("other page token: %d", rec.Code)
	}
}

func TestDataStoreRateLimitAndPurge(t *testing.T) {
	e := newEnv(t, func(c *config.Config) {
		c.Runtime, c.PageTokenTTL = true, time.Hour
		c.DataMaxValKB, c.DataMaxKBPage = 1, 64
	})
	p := e.seed("pub", db.SharePublic, map[string]string{"index.html": "<head></head>"})
	e.allow(p, db.PermData)
	tok := e.pageToken(p, runtime.KindPublic)
	for i := 0; i < 60; i++ {
		if rec, _ := e.data("PUT", "pub/k", tok, `1`); rec.Code != 200 {
			t.Fatalf("write %d: %d", i, rec.Code)
		}
	}
	if rec, _ := e.data("PUT", "pub/k", tok, `1`); rec.Code != 429 {
		t.Errorf("61st write: %d", rec.Code)
	}
	if rec, _ := e.data("GET", "pub/k", tok, ""); rec.Code != 200 {
		t.Errorf("reads are not limited: %d", rec.Code)
	}

	// purge cleans the data
	if err := e.db.DeletePage(t.Context(), p.ID); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := e.db.QueryRow(`SELECT COUNT(*) FROM page_data`).Scan(&n); err != nil || n != 0 {
		t.Errorf("rows after purge: %d %v", n, err)
	}
}
