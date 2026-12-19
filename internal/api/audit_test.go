package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// auditEntries fetches GET /api/v1/audit with the query and returns the entries.
func (e *env) auditEntries(query string) []map[string]any {
	e.t.Helper()
	code, b := e.do("GET", "/api/v1/audit"+query, nil, "", nil)
	if code != 200 {
		e.t.Fatalf("audit: %d %s", code, b)
	}
	var out struct {
		Entries []map[string]any `json:"entries"`
	}
	if err := json.Unmarshal(b, &out); err != nil {
		e.t.Fatal(err)
	}
	return out.Entries
}

func TestAuditShareAndPublish(t *testing.T) {
	e := newEnv(t)
	ar := targz(t, map[string]string{"index.html": helloHTML})
	if code, m := e.publish(map[string]any{"slug": "aud", "share": "public"}, ar); code != 201 {
		t.Fatalf("%d %v", code, m)
	}
	// Share public -> private: old and new mode, and who did it.
	if code, m := e.json("PUT", "/api/v1/pages/aud/share", map[string]any{"mode": "private"}); code != 200 {
		t.Fatalf("%d %v", code, m)
	}
	got := e.auditEntries("?slug=aud")
	if len(got) != 2 || got[0]["action"] != "page.share" || got[0]["actor"] != "token:laptop" || got[0]["slug"] != "aud" {
		t.Fatalf("entries: %v", got)
	}
	sm, _ := got[0]["details"].(map[string]any)["share_mode"].(map[string]any)
	if sm["old"] != "public" || sm["new"] != "private" || got[0]["summary"] != "share_mode public→private" {
		t.Fatalf("share details: %v", got[0])
	}
	if got[1]["action"] != "page.create" {
		t.Fatalf("create entry: %v", got[1])
	}
	// The same share again changes nothing and logs nothing.
	e.json("PUT", "/api/v1/pages/aud/share", map[string]any{"mode": "private"})
	if n := len(e.auditEntries("?slug=aud")); n != 2 {
		t.Fatalf("no-op share logged: %d entries", n)
	}

	// New content, no settings change: one version entry.
	if code, m := e.publish(map[string]any{"slug": "aud"}, targz(t, map[string]string{"index.html": helloHTML + "<!--2-->"})); code != 201 {
		t.Fatalf("%d %v", code, m)
	}
	got = e.auditEntries("?slug=aud&limit=1")
	ver, _ := got[0]["details"].(map[string]any)["version"].(map[string]any)
	if got[0]["action"] != "page.publish" || ver["old"] != float64(1) || ver["new"] != float64(2) || len(got[0]["details"].(map[string]any)) != 1 {
		t.Fatalf("publish entry: %v", got[0])
	}
	// Same archive again, no change: nothing logged.
	e.publish(map[string]any{"slug": "aud"}, targz(t, map[string]string{"index.html": helloHTML + "<!--2-->"}))
	if n := len(e.auditEntries("?slug=aud")); n != 3 {
		t.Fatalf("idempotent publish logged: %d entries", n)
	}
}

func TestAuditNeverLogsSecrets(t *testing.T) {
	e := newEnv(t)
	if code, m := e.publish(map[string]any{"slug": "pw"}, targz(t, map[string]string{"index.html": helloHTML})); code != 201 {
		t.Fatalf("%d %v", code, m)
	}
	const pass = "hunter2-password-x7"
	if code, m := e.json("PUT", "/api/v1/pages/pw/share", map[string]any{"mode": "password", "password": pass}); code != 200 {
		t.Fatalf("%d %v", code, m)
	}
	if code, m := e.json("POST", "/api/v1/secrets", map[string]any{"name": "gh", "value": secretValue,
		"upstream_base": "https://api.example.com/v1", "inject_kind": "header", "inject_name": "Authorization",
		"inject_template": "Bearer {{value}}"}); code != 201 {
		t.Fatalf("%d %v", code, m)
	}
	if code, m := e.json("PUT", "/api/v1/secrets/gh", map[string]any{"value": secretValue + "2",
		"upstream_base": "https://api.example.com/v1", "inject_kind": "header", "inject_name": "Authorization",
		"inject_template": "Bearer {{value}}"}); code != 200 {
		t.Fatalf("%d %v", code, m)
	}
	e.json("PATCH", "/api/v1/pages/pw", map[string]any{"allow": []string{"data"}})
	if code, b := e.do("PUT", "/api/v1/pages/pw/data/k", strings.NewReader(`"data-value-q9"`), "application/json", nil); code != 200 {
		t.Fatalf("data put: %d %s", code, b)
	}

	_, raw := e.do("GET", "/api/v1/audit?limit=500", nil, "", nil)
	var dump bytes.Buffer
	dump.Write(raw)
	rows, err := e.db.QueryContext(t.Context(), `SELECT details FROM audit_log`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var s string
		rows.Scan(&s)
		dump.WriteString(s)
	}
	rows.Close()
	for _, bad := range []string{pass, secretValue, "data-value-q9", "$argon2"} {
		if strings.Contains(dump.String(), bad) {
			t.Errorf("audit log contains %q", bad)
		}
	}
	for _, want := range []string{`"password":"set"`, "secret.create", "secret.update", "data.put"} {
		if !strings.Contains(dump.String(), want) {
			t.Errorf("audit log misses %q: %s", want, dump.String())
		}
	}
}

func TestAuditFilterAndOwner(t *testing.T) {
	e := newEnv(t)
	for _, s := range []string{"one", "two"} {
		if code, m := e.publish(map[string]any{"slug": s}, targz(t, map[string]string{"index.html": helloHTML})); code != 201 {
			t.Fatalf("%d %v", code, m)
		}
	}
	e.json("PATCH", "/api/v1/pages/two", map[string]any{"title": "Two"})
	got := e.auditEntries("?slug=one")
	if len(got) != 1 || got[0]["slug"] != "one" {
		t.Fatalf("slug filter: %v", got)
	}
	got = e.auditEntries("?slug=two")
	if len(got) != 2 || got[0]["action"] != "page.update" || got[0]["summary"] != "title Hello→Two" {
		t.Fatalf("slug filter two: %v", got)
	}
	// Paging with before.
	code, b := e.do("GET", "/api/v1/audit?limit=1", nil, "", nil)
	var pg struct {
		Entries    []map[string]any `json:"entries"`
		NextBefore *float64         `json:"next_before"`
	}
	json.Unmarshal(b, &pg)
	if code != 200 || len(pg.Entries) != 1 || pg.NextBefore == nil {
		t.Fatalf("page: %d %s", code, b)
	}

	// Owner session: login is logged, actor is "web".
	resp, err := http.Post(e.srv.URL+"/login", "application/json", strings.NewReader(`{"password":"pw"}`))
	if err != nil || resp.StatusCode != 204 {
		t.Fatalf("login %v %v", err, resp)
	}
	cookie := resp.Cookies()[0]
	code, _ = e.do("PATCH", "/api/v1/pages/one", strings.NewReader(`{"tags":["x"]}`), "application/json", func(r *http.Request) {
		r.Header.Del("Authorization")
		r.AddCookie(cookie)
		r.Header.Set("Origin", publicURL)
	})
	if code != 200 {
		t.Fatal(code)
	}
	all := e.auditEntries("")
	if all[0]["actor"] != "web" || all[0]["action"] != "page.update" || all[1]["action"] != "login" {
		t.Fatalf("owner entries: %v", all[:2])
	}
}
