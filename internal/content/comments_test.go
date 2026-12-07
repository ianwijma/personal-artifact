package content

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ianwijma/personal-artifact/internal/config"
	"github.com/ianwijma/personal-artifact/internal/db"
	"github.com/ianwijma/personal-artifact/internal/runtime"
)

func commentsEnv(t *testing.T) (*env, db.Page) {
	e := newEnv(t, func(c *config.Config) { c.Runtime, c.PageTokenTTL = true, time.Hour })
	return e, e.seed("pub", db.SharePublic, map[string]string{"index.html": "<head></head>"})
}

func (e *env) pageToken(p db.Page, kind string) string {
	p, _ = e.db.GetPageByID(e.t.Context(), p.ID)
	return e.srv.signer.Mint(runtime.Claims{PageID: p.ID, Created: p.CreatedAt, Version: p.CurrentVersion, Epoch: p.ShareEpoch, Kind: kind}, e.now)
}

func (e *env) comment(method, slug, token, body string) (int, map[string]any) {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(method, "/_pa/comments/"+slug, strings.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "PA-Page "+token)
	}
	e.h.ServeHTTP(rec, req)
	m := map[string]any{}
	_ = json.Unmarshal(rec.Body.Bytes(), &m)
	if rec.Header().Get("Access-Control-Allow-Origin") != "*" {
		e.t.Errorf("%s %s: no CORS header", method, slug)
	}
	return rec.Code, m
}

func TestViewerCommentsSetting(t *testing.T) {
	e, p := commentsEnv(t)
	tok := e.pageToken(p, runtime.KindPublic)

	// Off by default: both 403 (a bad token is still 401).
	if code, _ := e.comment("GET", "pub", tok, ""); code != 403 {
		t.Errorf("GET off: %d", code)
	}
	if code, _ := e.comment("POST", "pub", tok, `{"name":"Ann","body":"hi"}`); code != 403 {
		t.Errorf("POST off: %d", code)
	}
	if code, _ := e.comment("GET", "pub", "junk", ""); code != 401 {
		t.Errorf("bad token: %d", code)
	}
	if code, _ := e.comment("GET", "pub", "", ""); code != 401 {
		t.Errorf("no token: %d", code)
	}
	if got, _ := e.db.ListComments(t.Context(), p.ID); len(got) != 0 {
		t.Errorf("a comment was stored while off")
	}

	// Preflight works without a token.
	rec := e.do("OPTIONS", "/_pa/comments/pub")
	if rec.Code != 204 || !strings.Contains(rec.Header().Get("Access-Control-Allow-Methods"), "POST") {
		t.Errorf("preflight: %d %v", rec.Code, rec.Header())
	}

	on := true
	if err := e.db.UpdatePage(t.Context(), p.ID, db.PagePatch{ViewerComments: &on}); err != nil {
		t.Fatal(err)
	}
	// Link, password and public viewers can post once it is on.
	for _, kind := range []string{runtime.KindLink, runtime.KindPassword, runtime.KindPublic} {
		code, m := e.comment("POST", "pub", e.pageToken(p, kind), `{"name":"Ann","body":"from `+kind+`"}`)
		if code != 201 || m["author_kind"] != "viewer" || m["author_label"] != "Ann" || m["version"] != float64(1) {
			t.Fatalf("%s post: %d %v", kind, code, m)
		}
	}
	code, m := e.comment("GET", "pub", tok, "")
	if list, _ := m["comments"].([]any); code != 200 || len(list) != 3 {
		t.Fatalf("list: %d %v", code, m)
	}

	// Viewers can reply (D26) and anchor a comment.
	root := int64(m["comments"].([]any)[0].(map[string]any)["id"].(float64))
	body, _ := json.Marshal(map[string]any{"name": "Bob", "body": "agreed", "parent_id": root})
	if code, m = e.comment("POST", "pub", tok, string(body)); code != 201 || m["parent_id"] != float64(root) {
		t.Errorf("reply: %d %v", code, m)
	}
	anchored := `{"name":"Bob","body":"here","anchor":{"path":"index.html","quote":{"exact":"x","prefix":"","suffix":""}}}`
	if code, m = e.comment("POST", "pub", tok, anchored); code != 201 || m["quote"] != "x" {
		t.Errorf("anchored: %d %v", code, m)
	}

	// Name rules.
	for name, body := range map[string]string{
		"no name":   `{"body":"hi"}`,
		"blank":     `{"name":"  ","body":"hi"}`,
		"41 chars":  `{"name":"` + strings.Repeat("n", 41) + `","body":"hi"}`,
		"empty msg": `{"name":"Ann","body":" "}`,
	} {
		if code, _ := e.comment("POST", "pub", tok, body); code != 422 {
			t.Errorf("%s: %d", name, code)
		}
	}
	if code, _ := e.comment("POST", "pub", tok, `{"name":"`+strings.Repeat("é", 40)+`","body":"hi"}`); code != 201 {
		t.Errorf("40 chars: %d", code)
	}

	// A token of another page, and the owner-only verbs, do not work.
	other := e.seed("other", db.SharePublic, map[string]string{"index.html": "x"})
	if code, _ := e.comment("GET", "pub", e.pageToken(other, runtime.KindPublic), ""); code != 401 {
		t.Errorf("other page token: %d", code)
	}
	for _, method := range []string{"PATCH", "DELETE", "PUT"} {
		if code, _ := e.comment(method, "pub", tok, `{"state":"resolved"}`); code != http.StatusMethodNotAllowed {
			t.Errorf("%s: %d", method, code)
		}
	}

	// Turning it off again closes both.
	off := false
	_ = e.db.UpdatePage(t.Context(), p.ID, db.PagePatch{ViewerComments: &off})
	if code, _ := e.comment("GET", "pub", tok, ""); code != 403 {
		t.Errorf("GET after off: %d", code)
	}
}

func TestViewerCommentsRateLimit(t *testing.T) {
	e, p := commentsEnv(t)
	on := true
	_ = e.db.UpdatePage(t.Context(), p.ID, db.PagePatch{ViewerComments: &on})
	tok := e.pageToken(p, runtime.KindPublic)
	for i := 1; i <= 10; i++ {
		if code, _ := e.comment("POST", "pub", tok, `{"name":"Ann","body":"hi"}`); code != 201 {
			t.Fatalf("post %d: %d", i, code)
		}
	}
	if code, m := e.comment("POST", "pub", tok, `{"name":"Ann","body":"hi"}`); code != 429 {
		t.Errorf("11th post: %d %v", code, m)
	}
	// Reading is not limited.
	if code, _ := e.comment("GET", "pub", tok, ""); code != 200 {
		t.Errorf("GET after limit: %d", code)
	}
}
