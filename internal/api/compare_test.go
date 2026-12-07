package api

import "testing"

func TestCompareEndpoint(t *testing.T) {
	e := newEnv(t)
	v1 := "<html><head><title>t</title></head><body><p>one two three</p></body></html>"
	v2 := "<html><head><title>t</title></head><body><p>one two new three</p></body></html>"
	if code, m := e.publish(map[string]any{"slug": "c"}, targz(t, map[string]string{"index.html": v1, "same.html": v1})); code != 201 {
		t.Fatalf("%d %v", code, m)
	}
	if code, m := e.publish(map[string]any{"slug": "c"}, targz(t, map[string]string{"index.html": v2, "same.html": v1, "extra.html": v1})); code != 200 && code != 201 {
		t.Fatalf("%d %v", code, m)
	}
	code, m := e.json("GET", "/api/v1/pages/c/compare?a=1&b=2", nil)
	if code != 200 || m["added_words"] != float64(1) || m["removed_words"] != float64(0) || m["url"] != "https://pa.example/page/c@1~2/" {
		t.Fatalf("compare: %d %v", code, m)
	}
	got := map[string]string{}
	for _, f := range m["files"].([]any) {
		fm := f.(map[string]any)
		got[fm["path"].(string)] = fm["status"].(string)
	}
	if got["index.html"] != "changed" || got["same.html"] != "same" || got["extra.html"] != "added" {
		t.Errorf("files: %v", got)
	}
	if code, _ := e.json("GET", "/api/v1/pages/c/compare?a=1&b=9", nil); code != 404 {
		t.Errorf("unknown version: %d", code)
	}
	if code, _ := e.json("GET", "/api/v1/pages/c/compare?a=1", nil); code != 422 {
		t.Errorf("missing b: %d", code)
	}
	if code, _ := e.json("GET", "/api/v1/pages/nope/compare?a=1&b=2", nil); code != 404 {
		t.Errorf("missing page: %d", code)
	}
}
