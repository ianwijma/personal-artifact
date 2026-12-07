package server

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
)

func TestRequestLogRedactsPageToken(t *testing.T) {
	var buf bytes.Buffer
	deps := newDeps(t)
	deps.Logger = slog.New(slog.NewJSONHandler(&buf, nil))
	h := New(deps)
	do(h, "GET", "/embed/~SECRET.TOKENVALUE/site/app.css")
	do(h, "GET", "/embed/~SECRET.TOKENVALUE")
	out := buf.String()
	if strings.Contains(out, "SECRET") {
		t.Fatalf("token in log: %s", out)
	}
	if !strings.Contains(out, "/embed/~REDACTED/site/app.css") {
		t.Errorf("redacted path missing: %s", out)
	}
	if got := redactPath("/embed/site/app.css"); got != "/embed/site/app.css" {
		t.Errorf("clean path changed: %s", got)
	}
}
