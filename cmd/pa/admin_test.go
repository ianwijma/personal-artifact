package main

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ianwijma/personal-artifact/internal/auth"
)

func TestAdminHashPasswordAndToken(t *testing.T) {
	var out bytes.Buffer
	if err := adminCmd([]string{"hash-password"}, strings.NewReader("secret\n"), &out, nil); err != nil {
		t.Fatal(err)
	}
	hash := strings.TrimSpace(out.String())
	if ok, _ := auth.VerifyPassword("secret", hash); !ok {
		t.Fatal("hash does not verify")
	}

	env := map[string]string{
		"PA_PUBLIC_URL":          "https://pa.example",
		"PA_DB_PATH":             filepath.Join(t.TempDir(), "m.sqlite"),
		"PA_SECRET_KEY":          "MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=",
		"PA_OWNER_PASSWORD_HASH": hash,
	}
	out.Reset()
	if err := adminCmd([]string{"token", "create", "--label", "laptop"}, nil, &out, func(k string) string { return env[k] }); err != nil {
		t.Fatal(err)
	}
	if tok := strings.TrimSpace(out.String()); !strings.HasPrefix(tok, "pa_") || len(tok) != 46 {
		t.Fatalf("token %q", tok)
	}
	if err := adminCmd([]string{"token", "create"}, nil, &out, nil); err == nil {
		t.Fatal("missing label accepted")
	}
}
