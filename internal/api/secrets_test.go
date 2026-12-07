package api

import (
	"bytes"
	"net/http"
	"strings"
	"testing"
)

const secretValue = "sk-super-secret-value-9f3a"

func TestSecretsAPI(t *testing.T) {
	e := newEnv(t)
	if code, m := e.publish(map[string]any{"slug": "s"}, targz(t, map[string]string{"index.html": helloHTML})); code != 201 {
		t.Fatalf("%d %v", code, m)
	}
	body := map[string]any{"name": "gh", "value": secretValue, "upstream_base": "https://api.example.com/v1",
		"inject_kind": "header", "inject_name": "Authorization", "inject_template": "Bearer {{value}}"}
	everything := &bytes.Buffer{} // every response body, to prove the value never appears

	call := func(method, path string, v any) (int, map[string]any) {
		t.Helper()
		code, m := e.json(method, path, v)
		everything.WriteString(path)
		for k, x := range m {
			everything.WriteString(k)
			if s, ok := x.(string); ok {
				everything.WriteString(s)
			}
		}
		return code, m
	}

	code, m := call("POST", "/api/v1/secrets", body)
	if code != 201 || m["name"] != "gh" || m["rate_per_min"] != float64(60) {
		t.Fatalf("create: %d %v", code, m)
	}
	if _, has := m["value"]; has {
		t.Error("create output has a value field")
	}
	if code, _ = call("POST", "/api/v1/secrets", body); code != 409 {
		t.Errorf("duplicate: %d", code)
	}
	bad := map[string]any{"name": "x", "value": "v", "upstream_base": "http://plain.example", "inject_kind": "header", "inject_name": "X"}
	if code, m = call("POST", "/api/v1/secrets", bad); code != 422 {
		t.Errorf("http upstream: %d %v", code, m)
	}

	// Update without a value keeps the stored one (the ciphertext does not change).
	var before []byte
	_ = e.db.QueryRow(`SELECT ciphertext FROM secrets WHERE name = 'gh'`).Scan(&before)
	if bytes.Contains(before, []byte(secretValue)) {
		t.Error("stored plaintext")
	}
	upd := map[string]any{"upstream_base": "https://api.example.com/v2", "inject_kind": "query", "inject_name": "key", "rate_per_min": 5}
	if code, m = call("PUT", "/api/v1/secrets/gh", upd); code != 200 || m["upstream_base"] != "https://api.example.com/v2" || m["rate_per_min"] != float64(5) {
		t.Fatalf("update: %d %v", code, m)
	}
	var after []byte
	_ = e.db.QueryRow(`SELECT ciphertext FROM secrets WHERE name = 'gh'`).Scan(&after)
	if !bytes.Equal(before, after) {
		t.Error("value changed on update without value")
	}
	if code, _ = call("PUT", "/api/v1/secrets/new", upd); code != 422 { // create via PUT needs a value
		t.Errorf("PUT create without value: %d", code)
	}

	// Attach and detach.
	if code, m = call("PUT", "/api/v1/secrets/gh/pages/s", nil); code != 200 || len(m["pages"].([]any)) != 1 {
		t.Fatalf("attach: %d %v", code, m)
	}
	if code, _ = call("PUT", "/api/v1/secrets/gh/pages/nope", nil); code != 404 {
		t.Errorf("attach missing page: %d", code)
	}
	if code, _ = call("PUT", "/api/v1/secrets/nope/pages/s", nil); code != 404 {
		t.Errorf("attach missing secret: %d", code)
	}
	code, m = call("GET", "/api/v1/secrets", nil)
	list, _ := m["secrets"].([]any)
	if code != 200 || len(list) != 1 || list[0].(map[string]any)["pages"].([]any)[0] != "s" {
		t.Fatalf("list: %d %v", code, m)
	}
	if code, m = call("DELETE", "/api/v1/secrets/gh/pages/s", nil); code != 200 || len(m["pages"].([]any)) != 0 {
		t.Errorf("detach: %d %v", code, m)
	}
	if code, _ = call("DELETE", "/api/v1/secrets/gh", nil); code != 204 {
		t.Errorf("delete: %d", code)
	}
	if code, _ = call("DELETE", "/api/v1/secrets/gh", nil); code != 404 {
		t.Errorf("delete again: %d", code)
	}

	// The raw list body (all fields) never contains the value, nor does the log-able error path.
	_, raw := e.do("GET", "/api/v1/secrets", nil, "", nil)
	if strings.Contains(string(raw), secretValue) || strings.Contains(everything.String(), secretValue) {
		t.Error("secret value leaked in API output")
	}
	if code, b := e.do("POST", "/api/v1/secrets", strings.NewReader(`{"value":"`+secretValue+`" nope`), "application/json", nil); code != 422 || strings.Contains(string(b), secretValue) {
		t.Errorf("bad body echoes input: %d %s", code, b)
	}
	if code, _ := e.do("GET", "/api/v1/secrets", nil, "", func(r *http.Request) { r.Header.Del("Authorization") }); code != 401 {
		t.Errorf("no auth: %d", code)
	}
}
