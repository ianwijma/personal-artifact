// Package config parses and validates the server environment (spec section 11).
package config

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Config holds every server setting.
type Config struct {
	Listen        string
	PublicURL     string
	DBPath        string
	StorageURL    string
	SecretKey     []byte
	OwnerPassHash string

	PageSandbox      bool
	PageSources      string // "claude" or "open"
	PageSourcesExtra []string

	SessionTTL    time.Duration
	ViewerTTL     time.Duration
	TrashDays     int
	IdleDays      int
	SweepInterval time.Duration

	BackupInterval time.Duration
	BackupKeep     int

	MaxUploadMB int
	MaxFiles    int

	TrustedProxies []*net.IPNet
	LogLevel       string
	Dev            bool

	// M4+
	Runtime        bool
	LiveUpdate     bool
	PageTokenTTL   time.Duration
	Stats          bool
	DiffMaxKB      int
	DataMaxKBPage  int
	DataMaxValKB   int
	ProxyTimeout   time.Duration
	ProxyMaxMB     int
	ProxyAllowPriv bool

	// Page file storage (D46): server defaults; a page can carry its own.
	FilesMaxFileMB int
	FilesMaxMBPage int
}

// Load reads settings through getenv (os.Getenv in production) and validates them.
// All problems are reported together.
func Load(getenv func(string) string) (Config, error) {
	l := loader{get: getenv}
	c := Config{}

	c.Listen = l.str("PA_LISTEN", ":8080")
	c.PublicURL = l.str("PA_PUBLIC_URL", "")
	c.DBPath = l.str("PA_DB_PATH", "/data/meta.sqlite")
	c.StorageURL = l.str("PA_STORAGE_URL", "file:///data/artifacts")
	c.OwnerPassHash = l.str("PA_OWNER_PASSWORD_HASH", "")
	c.PageSandbox = l.boolean("PA_PAGE_SANDBOX", true)
	c.PageSources = l.str("PA_PAGE_SOURCES", "claude")
	c.PageSourcesExtra = strings.Fields(l.str("PA_PAGE_SOURCES_EXTRA", ""))
	c.SessionTTL = l.duration("PA_SESSION_TTL", 720*time.Hour)
	c.ViewerTTL = l.duration("PA_VIEWER_TTL", 720*time.Hour)
	c.TrashDays = l.integer("PA_TRASH_DAYS", 7)
	c.IdleDays = l.integer("PA_IDLE_DAYS", 0)
	c.SweepInterval = l.duration("PA_SWEEP_INTERVAL", time.Hour)
	c.BackupInterval = l.duration("PA_BACKUP_INTERVAL", 6*time.Hour)
	c.BackupKeep = l.integer("PA_BACKUP_KEEP", 14)
	c.MaxUploadMB = l.integer("PA_MAX_UPLOAD_MB", 50)
	c.MaxFiles = l.integer("PA_MAX_FILES", 2000)
	c.LogLevel = strings.ToLower(l.str("PA_LOG_LEVEL", "info"))
	c.Dev = l.boolean("PA_DEV", false)
	c.Runtime = l.boolean("PA_RUNTIME", true)
	c.LiveUpdate = l.boolean("PA_LIVE_UPDATE", true)
	c.PageTokenTTL = l.duration("PA_PAGE_TOKEN_TTL", 24*time.Hour)
	c.Stats = l.boolean("PA_STATS", true)
	c.DiffMaxKB = l.integer("PA_DIFF_MAX_KB", 5120)
	c.DataMaxKBPage = l.integer("PA_DATA_MAX_KB_PER_PAGE", 1024)
	c.DataMaxValKB = l.integer("PA_DATA_MAX_VALUE_KB", 64)
	c.ProxyTimeout = l.duration("PA_PROXY_TIMEOUT", 30*time.Second)
	c.ProxyMaxMB = l.integer("PA_PROXY_MAX_MB", 10)
	c.ProxyAllowPriv = l.boolean("PA_PROXY_ALLOW_PRIVATE", false)
	c.FilesMaxFileMB = l.integer("PA_FILES_MAX_FILE_MB", 5)
	c.FilesMaxMBPage = l.integer("PA_FILES_MAX_MB_PER_PAGE", 100)

	// Secret key: base64, at least 32 decoded bytes.
	if raw := l.str("PA_SECRET_KEY", ""); raw == "" {
		l.errf("PA_SECRET_KEY is required")
	} else if key, err := decodeBase64(raw); err != nil {
		l.errf("PA_SECRET_KEY is not valid base64")
	} else if len(key) < 32 {
		l.errf("PA_SECRET_KEY must decode to at least 32 bytes (got %d)", len(key))
	} else {
		c.SecretKey = key
	}

	// Public URL.
	if c.PublicURL == "" {
		l.errf("PA_PUBLIC_URL is required")
	} else {
		u, err := url.Parse(c.PublicURL)
		switch {
		case err != nil || u.Host == "":
			l.errf("PA_PUBLIC_URL is not a valid URL: %q", c.PublicURL)
		case u.Scheme != "https" && !(u.Scheme == "http" && c.Dev):
			l.errf("PA_PUBLIC_URL must be https (http only with PA_DEV=1)")
		default:
			c.PublicURL = strings.TrimRight(c.PublicURL, "/")
		}
	}

	// Owner password hash.
	if c.OwnerPassHash == "" {
		l.errf("PA_OWNER_PASSWORD_HASH is required")
	} else if !strings.HasPrefix(c.OwnerPassHash, "$argon2id$") {
		l.errf("PA_OWNER_PASSWORD_HASH must be an argon2id PHC string")
	}

	if c.PageSources != "claude" && c.PageSources != "open" {
		l.errf("PA_PAGE_SOURCES must be \"claude\" or \"open\"")
	}
	switch c.LogLevel {
	case "debug", "info", "warn", "error":
	default:
		l.errf("PA_LOG_LEVEL must be debug, info, warn or error")
	}
	if !strings.Contains(c.StorageURL, "://") {
		l.errf("PA_STORAGE_URL must be a URL such as file:///data/artifacts")
	}

	// Trusted proxies.
	for _, s := range strings.Split(l.str("PA_TRUSTED_PROXIES", "10.0.0.0/8"), ",") {
		for _, f := range strings.Fields(s) {
			_, n, err := net.ParseCIDR(f)
			if err != nil {
				l.errf("PA_TRUSTED_PROXIES: invalid CIDR %q", f)
				continue
			}
			c.TrustedProxies = append(c.TrustedProxies, n)
		}
	}

	// Range checks.
	l.positive("PA_SESSION_TTL", c.SessionTTL > 0)
	l.positive("PA_VIEWER_TTL", c.ViewerTTL > 0)
	l.positive("PA_SWEEP_INTERVAL", c.SweepInterval > 0)
	l.positive("PA_PAGE_TOKEN_TTL", c.PageTokenTTL > 0)
	l.positive("PA_PROXY_TIMEOUT", c.ProxyTimeout > 0)
	l.positive("PA_TRASH_DAYS", c.TrashDays > 0)
	l.positive("PA_MAX_UPLOAD_MB", c.MaxUploadMB > 0)
	l.positive("PA_MAX_FILES", c.MaxFiles > 0)
	l.positive("PA_PROXY_MAX_MB", c.ProxyMaxMB > 0)
	l.positive("PA_DIFF_MAX_KB", c.DiffMaxKB > 0)
	l.positive("PA_DATA_MAX_KB_PER_PAGE", c.DataMaxKBPage > 0)
	l.positive("PA_DATA_MAX_VALUE_KB", c.DataMaxValKB > 0)
	l.positive("PA_FILES_MAX_FILE_MB", c.FilesMaxFileMB > 0)
	l.positive("PA_FILES_MAX_MB_PER_PAGE", c.FilesMaxMBPage > 0)
	if c.IdleDays < 0 {
		l.errf("PA_IDLE_DAYS must be >= 0")
	}
	if c.BackupInterval < 0 {
		l.errf("PA_BACKUP_INTERVAL must be >= 0")
	}
	if c.BackupKeep < 1 {
		l.errf("PA_BACKUP_KEEP must be >= 1")
	}

	if len(l.errs) > 0 {
		return Config{}, errors.New("invalid configuration: " + strings.Join(l.errs, "; "))
	}
	return c, nil
}

type loader struct {
	get  func(string) string
	errs []string
}

func (l *loader) errf(format string, a ...any) {
	l.errs = append(l.errs, fmt.Sprintf(format, a...))
}

func (l *loader) positive(name string, ok bool) {
	if !ok {
		l.errf("%s must be > 0", name)
	}
}

func (l *loader) str(name, def string) string {
	if v := strings.TrimSpace(l.get(name)); v != "" {
		return v
	}
	return def
}

func (l *loader) boolean(name string, def bool) bool {
	v := l.str(name, "")
	if v == "" {
		return def
	}
	switch strings.ToLower(v) {
	case "1", "true":
		return true
	case "0", "false":
		return false
	}
	l.errf("%s must be true/false or 1/0, got %q", name, v)
	return def
}

func (l *loader) integer(name string, def int) int {
	v := l.str(name, "")
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		l.errf("%s must be an integer, got %q", name, v)
		return def
	}
	return n
}

func (l *loader) duration(name string, def time.Duration) time.Duration {
	v := l.str(name, "")
	if v == "" {
		return def
	}
	// A bare "0" disables (backup interval); ParseDuration accepts "0".
	d, err := time.ParseDuration(v)
	if err != nil {
		l.errf("%s must be a duration like 6h, got %q", name, v)
		return def
	}
	return d
}

func decodeBase64(s string) ([]byte, error) {
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if b, err := enc.DecodeString(s); err == nil {
			return b, nil
		}
	}
	return nil, errors.New("invalid base64")
}
