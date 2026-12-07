package api

import (
	"strconv"
	"strings"
	"testing"
)

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

func TestCommentsFlow(t *testing.T) {
	e := newEnv(t)
	if code, m := e.publish(map[string]any{"slug": "c"}, targz(t, map[string]string{"index.html": helloHTML})); code != 201 {
		t.Fatalf("%d %v", code, m)
	}
	anchor := map[string]any{"path": "index.html", "quote": map[string]any{"exact": "hello", "prefix": "say ", "suffix": " world"}}

	code, root := e.json("POST", "/api/v1/pages/c/comments", map[string]any{"body": "fix this", "anchor": anchor})
	if code != 201 || root["author_kind"] != "agent" || root["author_label"] != "laptop" ||
		root["version"] != float64(1) || root["path"] != "index.html" || root["quote"] != "hello" || root["state"] != "open" {
		t.Fatalf("create: %d %v", code, root)
	}
	rootID := int64(root["id"].(float64))
	code, whole := e.json("POST", "/api/v1/pages/c/comments", map[string]any{"body": "whole page"})
	if code != 201 || whole["anchor"] != nil || whole["quote"] != "" {
		t.Fatalf("whole-page: %d %v", code, whole)
	}

	// Replies: one level only, no anchor, take the root's version.
	code, reply := e.json("POST", "/api/v1/pages/c/comments", map[string]any{"body": "done", "parent_id": rootID})
	if code != 201 || reply["parent_id"] != root["id"] || reply["version"] != root["version"] {
		t.Fatalf("reply: %d %v", code, reply)
	}
	if code, m := e.json("POST", "/api/v1/pages/c/comments", map[string]any{"body": "x", "parent_id": reply["id"]}); code != 422 || errCode(m) != "invalid_parent" {
		t.Errorf("reply to reply: %d %v", code, m)
	}
	if code, m := e.json("POST", "/api/v1/pages/c/comments", map[string]any{"body": "x", "parent_id": rootID, "anchor": anchor}); code != 422 {
		t.Errorf("anchored reply: %d %v", code, m)
	}

	// Validation.
	for name, body := range map[string]map[string]any{
		"empty":      {"body": "  "},
		"too large":  {"body": strings.Repeat("a", 10<<10+1)},
		"no path":    {"body": "x", "anchor": map[string]any{"quote": map[string]any{"exact": "a"}}},
		"no exact":   {"body": "x", "anchor": map[string]any{"path": "a.html", "quote": map[string]any{}}},
		"bad prefix": {"body": "x", "anchor": map[string]any{"path": "a.html", "quote": map[string]any{"exact": "a", "prefix": strings.Repeat("p", 33)}}},
		"bad ver":    {"body": "x", "version": 9},
	} {
		if code, _ := e.json("POST", "/api/v1/pages/c/comments", body); code != 422 {
			t.Errorf("%s: %d", name, code)
		}
	}
	if code, _ := e.json("POST", "/api/v1/pages/c/comments", map[string]any{"body": strings.Repeat("a", 10<<10)}); code != 201 {
		t.Errorf("10 KB body: %d", code)
	}
	if code, _ := e.json("POST", "/api/v1/pages/nope/comments", map[string]any{"body": "x"}); code != 404 {
		t.Errorf("missing page: %d", code)
	}

	// Resolve, filter, reopen. Replies follow their root.
	if code, m := e.json("PATCH", "/api/v1/comments/"+itoa(rootID), map[string]any{"state": "resolved"}); code != 200 || m["state"] != "resolved" {
		t.Fatalf("resolve: %d %v", code, m)
	}
	if code, m := e.json("PATCH", "/api/v1/comments/"+itoa(int64(reply["id"].(float64))), map[string]any{"state": "resolved"}); code != 422 {
		t.Errorf("resolve reply: %d %v", code, m)
	}
	count := func(q string) int {
		t.Helper()
		code, m := e.json("GET", "/api/v1/pages/c/comments"+q, nil)
		if code != 200 {
			t.Fatalf("list %s: %d %v", q, code, m)
		}
		return len(m["comments"].([]any))
	}
	if n := count("?state=resolved"); n != 2 { // root + reply
		t.Errorf("resolved: %d", n)
	}
	if n := count("?state=open"); n != 2 { // whole-page + the 10 KB one
		t.Errorf("open: %d", n)
	}
	if n := count(""); n != 4 {
		t.Errorf("all: %d", n)
	}
	if n := count("?version=2"); n != 0 {
		t.Errorf("version=2: %d", n)
	}
	if n := count("?since=2999-01-01T00:00:00Z"); n != 0 {
		t.Errorf("since future: %d", n)
	}
	if code, _ := e.json("GET", "/api/v1/pages/c/comments?state=bogus", nil); code != 422 {
		t.Errorf("bad state: %d", code)
	}
	if code, m := e.json("PATCH", "/api/v1/comments/"+itoa(rootID), map[string]any{"state": "open", "body": "edited"}); code != 200 || m["state"] != "open" || m["body"] != "edited" {
		t.Errorf("reopen+edit: %d %v", code, m)
	}

	// Delete a root takes its replies along.
	if code, _ := e.json("DELETE", "/api/v1/comments/"+itoa(rootID), nil); code != 204 {
		t.Fatalf("delete: %d", code)
	}
	if n := count(""); n != 2 {
		t.Errorf("after delete: %d", n)
	}
	if code, _ := e.json("DELETE", "/api/v1/comments/"+itoa(rootID), nil); code != 404 {
		t.Errorf("delete twice: %d", code)
	}

	// Purging the page removes its comments.
	p, _ := e.db.GetPageBySlug(t.Context(), "c")
	e.json("DELETE", "/api/v1/pages/c", nil)
	if code, _ := e.json("DELETE", "/api/v1/pages/c?purge=true", nil); code != 204 {
		t.Fatalf("purge: %d", code)
	}
	if left, err := e.db.ListComments(t.Context(), p.ID); err != nil || len(left) != 0 {
		t.Errorf("comments after purge: %d %v", len(left), err)
	}
}

func TestShareViewerComments(t *testing.T) {
	e := newEnv(t)
	e.publish(map[string]any{"slug": "v"}, targz(t, map[string]string{"index.html": helloHTML}))
	_, m := e.json("GET", "/api/v1/pages/v", nil)
	if m["viewer_comments"] != false {
		t.Fatalf("default: %v", m)
	}
	code, m := e.json("PUT", "/api/v1/pages/v/share", map[string]any{"mode": "private", "viewer_comments": true})
	if code != 200 || m["viewer_comments"] != true {
		t.Fatalf("on: %d %v", code, m)
	}
	// Absent keeps the setting.
	if _, m = e.json("PUT", "/api/v1/pages/v/share", map[string]any{"mode": "public"}); m["viewer_comments"] != true {
		t.Errorf("kept: %v", m)
	}
	if _, m = e.json("PUT", "/api/v1/pages/v/share", map[string]any{"mode": "public", "viewer_comments": false}); m["viewer_comments"] != false {
		t.Errorf("off: %v", m)
	}
	if _, m = e.json("GET", "/api/v1/pages/v", nil); m["viewer_comments"] != false {
		t.Errorf("page: %v", m)
	}
}
