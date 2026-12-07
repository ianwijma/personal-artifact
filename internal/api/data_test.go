package api

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestOwnerData(t *testing.T) {
	e := newEnv(t)
	if code, m := e.publish(map[string]any{"slug": "d"}, targz(t, map[string]string{"index.html": helloHTML})); code != 201 {
		t.Fatalf("%d %v", code, m)
	}
	put := func(key, body string) (int, map[string]any) {
		code, b := e.do("PUT", "/api/v1/pages/d/data/"+key, strings.NewReader(body), "application/json", nil)
		m := map[string]any{}
		_ = json.Unmarshal(b, &m)
		return code, m
	}
	if code, m := put("a:1", `{"n":1}`); code != 200 || m["key"] != "a:1" {
		t.Fatalf("put: %d %v", code, m)
	}
	put("b", `"two"`)
	code, m := e.json("GET", "/api/v1/pages/d/data", nil)
	if items, _ := m["items"].([]any); code != 200 || len(items) != 2 {
		t.Fatalf("list: %d %v", code, m)
	}
	code, m = e.json("GET", "/api/v1/pages/d/data?prefix=a", nil)
	if items, _ := m["items"].([]any); code != 200 || len(items) != 1 {
		t.Fatalf("prefix: %d %v", code, m)
	}
	if code, m = e.json("GET", "/api/v1/pages/d/data/b", nil); code != 200 || m["value"] != "two" {
		t.Fatalf("get: %d %v", code, m)
	}
	if code, _ := put("bad%20key", `1`); code != 422 {
		t.Errorf("bad key: %d", code)
	}
	if code, _ := put("c", `{nope`); code != 422 {
		t.Errorf("bad json: %d", code)
	}
	if code, m := put("big", `"`+strings.Repeat("x", 65*1024)+`"`); code != 413 || errCode(m) != "quota_exceeded" {
		t.Errorf("too big: %d %v", code, m)
	}
	if code, _ := e.json("DELETE", "/api/v1/pages/d/data/b", nil); code != 204 {
		t.Errorf("delete: %d", code)
	}
	if code, _ := e.json("GET", "/api/v1/pages/d/data/b", nil); code != 404 {
		t.Errorf("get deleted: %d", code)
	}
	if code, _ := e.json("DELETE", "/api/v1/pages/d/data", nil); code != 204 {
		t.Errorf("clear: %d", code)
	}
	if _, m = e.json("GET", "/api/v1/pages/d/data", nil); len(m["items"].([]any)) != 0 {
		t.Errorf("after clear: %v", m)
	}
	if code, _ := e.json("GET", "/api/v1/pages/nope/data", nil); code != 404 {
		t.Errorf("missing page: %d", code)
	}
}
