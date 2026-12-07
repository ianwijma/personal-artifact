package config

import (
	"encoding/base64"
	"strings"
	"testing"
	"time"
)

func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func validEnv() map[string]string {
	return map[string]string{
		"PA_PUBLIC_URL":          "https://artifacts.example/",
		"PA_SECRET_KEY":          base64.StdEncoding.EncodeToString([]byte(strings.Repeat("k", 32))),
		"PA_OWNER_PASSWORD_HASH": "$argon2id$v=19$m=65536,t=3,p=2$c2FsdA$aGFzaA",
	}
}

func TestLoadDefaults(t *testing.T) {
	c, err := Load(env(validEnv()))
	if err != nil {
		t.Fatal(err)
	}
	if c.Listen != ":8080" || c.DBPath != "/data/meta.sqlite" || c.StorageURL != "file:///data/artifacts" {
		t.Errorf("bad defaults: %+v", c)
	}
	if c.PublicURL != "https://artifacts.example" {
		t.Errorf("trailing slash not trimmed: %q", c.PublicURL)
	}
	if !c.PageSandbox || c.PageSources != "claude" || c.SessionTTL != 720*time.Hour || c.TrashDays != 7 {
		t.Errorf("bad defaults: %+v", c)
	}
	if c.BackupInterval != 6*time.Hour || c.BackupKeep != 14 || c.MaxUploadMB != 50 || c.MaxFiles != 2000 {
		t.Errorf("bad defaults: %+v", c)
	}
	if len(c.TrustedProxies) != 1 || len(c.SecretKey) != 32 || c.Dev || !c.Runtime {
		t.Errorf("bad defaults: %+v", c)
	}
}

func TestLoadOverrides(t *testing.T) {
	e := validEnv()
	e["PA_PAGE_SANDBOX"] = "false"
	e["PA_PAGE_SOURCES"] = "open"
	e["PA_PAGE_SOURCES_EXTRA"] = "https://a.example https://b.example"
	e["PA_BACKUP_INTERVAL"] = "0"
	e["PA_TRUSTED_PROXIES"] = "10.0.0.0/8, 192.168.0.0/16"
	e["PA_MAX_FILES"] = "10"
	c, err := Load(env(e))
	if err != nil {
		t.Fatal(err)
	}
	if c.PageSandbox || c.PageSources != "open" || len(c.PageSourcesExtra) != 2 {
		t.Errorf("overrides not applied: %+v", c)
	}
	if c.BackupInterval != 0 || len(c.TrustedProxies) != 2 || c.MaxFiles != 10 {
		t.Errorf("overrides not applied: %+v", c)
	}
}

func TestLoadDevAllowsHTTP(t *testing.T) {
	e := validEnv()
	e["PA_PUBLIC_URL"] = "http://localhost:8080"
	e["PA_DEV"] = "1"
	if _, err := Load(env(e)); err != nil {
		t.Fatal(err)
	}
}

func TestLoadErrors(t *testing.T) {
	short := base64.StdEncoding.EncodeToString([]byte("short"))
	cases := []struct {
		name string
		mut  func(map[string]string)
		want string
	}{
		{"missing public url", func(e map[string]string) { delete(e, "PA_PUBLIC_URL") }, "PA_PUBLIC_URL is required"},
		{"http without dev", func(e map[string]string) { e["PA_PUBLIC_URL"] = "http://x.example" }, "must be https"},
		{"bad public url", func(e map[string]string) { e["PA_PUBLIC_URL"] = "not a url" }, "PA_PUBLIC_URL"},
		{"missing secret", func(e map[string]string) { delete(e, "PA_SECRET_KEY") }, "PA_SECRET_KEY is required"},
		{"secret not base64", func(e map[string]string) { e["PA_SECRET_KEY"] = "!!!" }, "not valid base64"},
		{"secret too short", func(e map[string]string) { e["PA_SECRET_KEY"] = short }, "at least 32 bytes"},
		{"missing hash", func(e map[string]string) { delete(e, "PA_OWNER_PASSWORD_HASH") }, "PA_OWNER_PASSWORD_HASH is required"},
		{"hash not argon2id", func(e map[string]string) { e["PA_OWNER_PASSWORD_HASH"] = "plain" }, "argon2id"},
		{"bad sources", func(e map[string]string) { e["PA_PAGE_SOURCES"] = "all" }, "PA_PAGE_SOURCES"},
		{"bad bool", func(e map[string]string) { e["PA_PAGE_SANDBOX"] = "maybe" }, "PA_PAGE_SANDBOX"},
		{"bad int", func(e map[string]string) { e["PA_MAX_FILES"] = "many" }, "PA_MAX_FILES"},
		{"zero files", func(e map[string]string) { e["PA_MAX_FILES"] = "0" }, "PA_MAX_FILES"},
		{"bad duration", func(e map[string]string) { e["PA_SESSION_TTL"] = "soon" }, "PA_SESSION_TTL"},
		{"negative duration", func(e map[string]string) { e["PA_SWEEP_INTERVAL"] = "-1h" }, "PA_SWEEP_INTERVAL"},
		{"negative backup", func(e map[string]string) { e["PA_BACKUP_INTERVAL"] = "-1h" }, "PA_BACKUP_INTERVAL"},
		{"backup keep zero", func(e map[string]string) { e["PA_BACKUP_KEEP"] = "0" }, "PA_BACKUP_KEEP"},
		{"negative idle", func(e map[string]string) { e["PA_IDLE_DAYS"] = "-1" }, "PA_IDLE_DAYS"},
		{"bad cidr", func(e map[string]string) { e["PA_TRUSTED_PROXIES"] = "nope" }, "PA_TRUSTED_PROXIES"},
		{"bad log level", func(e map[string]string) { e["PA_LOG_LEVEL"] = "loud" }, "PA_LOG_LEVEL"},
		{"bad storage url", func(e map[string]string) { e["PA_STORAGE_URL"] = "/data" }, "PA_STORAGE_URL"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := validEnv()
			tc.mut(e)
			_, err := Load(env(e))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("want error containing %q, got %v", tc.want, err)
			}
		})
	}
}

func TestLoadReportsAllErrors(t *testing.T) {
	_, err := Load(env(map[string]string{}))
	if err == nil {
		t.Fatal("expected error")
	}
	for _, w := range []string{"PA_PUBLIC_URL", "PA_SECRET_KEY", "PA_OWNER_PASSWORD_HASH"} {
		if !strings.Contains(err.Error(), w) {
			t.Errorf("error missing %s: %v", w, err)
		}
	}
}
