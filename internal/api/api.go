package api

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ianwijma/personal-artifact/internal/auth"
	"github.com/ianwijma/personal-artifact/internal/blob"
	"github.com/ianwijma/personal-artifact/internal/config"
	"github.com/ianwijma/personal-artifact/internal/db"
	"github.com/ianwijma/personal-artifact/internal/diff"
	"github.com/ianwijma/personal-artifact/internal/runtime"
	"github.com/ianwijma/personal-artifact/internal/secrets"
	"github.com/ianwijma/personal-artifact/internal/stats"
)

// Deps are the API's dependencies.
type Deps struct {
	Config config.Config
	DB     *db.DB
	Blob   blob.Store
	Logger *slog.Logger
	Now    func() time.Time
	Auth   *auth.Auth
	// Diff is the compare engine shared with the content server (nil = own engine).
	Diff *diff.Engine
	// BlobMu is shared with the sweeper: publish holds RLock from before blob
	// writes until its DB tx commits; blob GC holds Lock.
	BlobMu *sync.RWMutex
	// Broker gets an event on publish and rollback (nil = none).
	Broker *runtime.Broker
}

// API serves /api/v1.
type API struct {
	deps      Deps
	diff      *diff.Engine
	secretKey []byte // AES key of the proxy secrets
}

// New builds the API.
func New(d Deps) *API {
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.Logger == nil {
		d.Logger = slog.Default()
	}
	if d.BlobMu == nil {
		d.BlobMu = &sync.RWMutex{}
	}
	if d.Diff == nil {
		d.Diff = &diff.Engine{DB: d.DB, Blob: d.Blob, MaxBytes: d.Config.DiffMaxKB * 1024}
	}
	return &API{deps: d, diff: d.Diff, secretKey: secrets.DeriveKey(d.Config.SecretKey)}
}

// Handler returns the handler for every /api/v1/ path (the full path is
// routed; the server does not strip the prefix).
func (a *API) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/whoami", a.whoami)
	mux.HandleFunc("GET /api/v1/audit", a.listAudit)
	mux.HandleFunc("POST /api/v1/publish", a.publish)
	mux.HandleFunc("GET /api/v1/pages", a.listPages)
	mux.HandleFunc("GET /api/v1/pages/{slug}", a.getPage)
	mux.HandleFunc("PATCH /api/v1/pages/{slug}", a.patchPage)
	mux.HandleFunc("GET /api/v1/pages/{slug}/stats", a.pageStats)
	mux.HandleFunc("GET /api/v1/pages/{slug}/compare", a.compare)
	mux.HandleFunc("GET /api/v1/pages/{slug}/versions", a.listVersions)
	mux.HandleFunc("GET /api/v1/pages/{slug}/versions/{n}/archive", a.archive)
	mux.HandleFunc("POST /api/v1/pages/{slug}/rollback", a.rollback)
	mux.HandleFunc("PUT /api/v1/pages/{slug}/share", a.share)
	mux.HandleFunc("DELETE /api/v1/pages/{slug}", a.deletePage)
	mux.HandleFunc("POST /api/v1/pages/{slug}/restore", a.restore)
	mux.HandleFunc("GET /api/v1/pages/{slug}/comments", a.listComments)
	mux.HandleFunc("POST /api/v1/pages/{slug}/comments", a.createComment)
	mux.HandleFunc("GET /api/v1/pages/{slug}/data", a.listData)
	mux.HandleFunc("DELETE /api/v1/pages/{slug}/data", a.clearData)
	mux.HandleFunc("GET /api/v1/pages/{slug}/data/{key}", a.getData)
	mux.HandleFunc("PUT /api/v1/pages/{slug}/data/{key}", a.putData)
	mux.HandleFunc("DELETE /api/v1/pages/{slug}/data/{key}", a.deleteData)
	mux.HandleFunc("GET /api/v1/pages/{slug}/versions/{n}/files", a.versionFiles)
	mux.HandleFunc("GET /api/v1/pages/{slug}/files", a.listFiles)
	mux.HandleFunc("DELETE /api/v1/pages/{slug}/files", a.clearFiles)
	mux.HandleFunc("GET /api/v1/pages/{slug}/files/{name}", a.getFile)
	mux.HandleFunc("PUT /api/v1/pages/{slug}/files/{name}", a.putFile)
	mux.HandleFunc("DELETE /api/v1/pages/{slug}/files/{name}", a.deleteFile)
	mux.HandleFunc("GET /api/v1/secrets", a.listSecrets)
	mux.HandleFunc("POST /api/v1/secrets", a.createSecret)
	mux.HandleFunc("PUT /api/v1/secrets/{name}", a.putSecret)
	mux.HandleFunc("DELETE /api/v1/secrets/{name}", a.deleteSecret)
	mux.HandleFunc("PUT /api/v1/secrets/{name}/pages/{slug}", a.attachSecret)
	mux.HandleFunc("DELETE /api/v1/secrets/{name}/pages/{slug}", a.attachSecret)
	mux.HandleFunc("GET /api/v1/comments/{id}", a.getComment)
	mux.HandleFunc("PATCH /api/v1/comments/{id}", a.patchComment)
	mux.HandleFunc("DELETE /api/v1/comments/{id}", a.deleteComment)
	mux.Handle("GET /api/v1/tokens", auth.RequireOwner(http.HandlerFunc(a.listTokens)))
	mux.Handle("POST /api/v1/tokens", auth.RequireOwner(http.HandlerFunc(a.createToken)))
	mux.Handle("DELETE /api/v1/tokens/{id}", auth.RequireOwner(http.HandlerFunc(a.revokeToken)))
	mux.HandleFunc("/api/v1/", func(w http.ResponseWriter, r *http.Request) {
		auth.WriteError(w, http.StatusNotFound, "not_found", "no such endpoint")
	})
	return a.deps.Auth.APIMiddleware(mux)
}

// apiErr is a failure with its HTTP status and API code.
type apiErr struct {
	status int
	code   string
	msg    string
}

func (e *apiErr) write(w http.ResponseWriter) { auth.WriteError(w, e.status, e.code, e.msg) }

func invalid(code, msg string) *apiErr {
	return &apiErr{http.StatusUnprocessableEntity, code, msg}
}

func (a *API) internal(w http.ResponseWriter, err error) {
	a.deps.Logger.Error("api", "err", err)
	auth.WriteError(w, http.StatusInternalServerError, "internal", "internal error")
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// tokenID is the acting token (nil for the owner session).
func tokenID(r *http.Request) *int64 {
	if id, ok := auth.IdentityFrom(r.Context()); ok && !id.Owner && id.TokenID != 0 {
		v := id.TokenID
		return &v
	}
	return nil
}

func (a *API) whoami(w http.ResponseWriter, r *http.Request) {
	id, _ := auth.IdentityFrom(r.Context())
	if id.Owner {
		writeJSON(w, http.StatusOK, map[string]any{"owner": true})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"token_label": id.TokenLabel})
}

// loadPage finds the page named in the path (trashed ones included).
func (a *API) loadPage(w http.ResponseWriter, r *http.Request) (db.Page, bool) {
	p, err := a.deps.DB.GetPageBySlug(r.Context(), r.PathValue("slug"))
	if errors.Is(err, db.ErrNotFound) {
		auth.WriteError(w, http.StatusNotFound, "not_found", "no such page")
		return db.Page{}, false
	}
	if err != nil {
		a.internal(w, err)
		return db.Page{}, false
	}
	return p, true
}

// --- output shapes ---

// Times are RFC3339 UTC strings; absent = null.
func ts(v *int64) *string {
	if v == nil {
		return nil
	}
	s := time.Unix(*v, 0).UTC().Format(time.RFC3339)
	return &s
}

func tsv(v int64) string { return time.Unix(v, 0).UTC().Format(time.RFC3339) }

type pageOut struct {
	Slug          string   `json:"slug"`
	URL           string   `json:"url"`
	Version       int64    `json:"version"`
	Kind          string   `json:"kind"`
	Title         string   `json:"title"`
	ShareMode     string   `json:"share_mode"`
	SecretURL     string   `json:"secret_url,omitempty"`
	ExpiresAt     *string  `json:"expires_at"`
	IdleExempt    bool     `json:"idle_exempt"`
	TrashedAt     *string  `json:"trashed_at"`
	TrashReason   string   `json:"trash_reason,omitempty"`
	Tags          []string `json:"tags"`
	Account       string   `json:"account"`
	CreatedAt     string   `json:"created_at"`
	UpdatedAt     string   `json:"updated_at"`
	VersionsCount *int     `json:"versions_count,omitempty"`

	ShareExpiresAt *string `json:"share_expires_at"`
	ViewsTotal     int64   `json:"views_total"`
	Views30d       int64   `json:"views_30d"`
	LastViewedAt   *string `json:"last_viewed_at"`

	ViewerComments bool `json:"viewer_comments"`

	SizeBytes     int64    `json:"size_bytes"`     // the current version's files
	VersionsBytes int64    `json:"versions_bytes"` // all versions, identical files counted once
	Allow         []string `json:"allow"`          // app permissions (D44)
	Files         filesOut `json:"files"`          // stored files: usage and limits (D45, D46)
}

type publishOut struct {
	pageOut
	Created  bool     `json:"created"`
	Warnings []string `json:"warnings"`
}

type versionOut struct {
	Number       int64  `json:"number"`
	Kind         string `json:"kind"`
	Entry        string `json:"entry"`
	Title        string `json:"title"`
	SizeBytes    int64  `json:"size_bytes"`
	FileCount    int64  `json:"file_count"`
	ManifestHash string `json:"manifest_hash"`
	Account      string `json:"account"`
	Current      bool   `json:"current"`
	CreatedAt    string `json:"created_at"`
}

func (a *API) pageURL(slug string) string {
	return strings.TrimRight(a.deps.Config.PublicURL, "/") + "/page/" + slug
}

func (a *API) secretURL(p db.Page) string {
	return strings.TrimRight(a.deps.Config.PublicURL, "/") + "/_pa/s/" + p.Slug + "/" +
		auth.LinkSecret(a.deps.Config.SecretKey, auth.PageKey(p.Slug, p.ID, p.CreatedAt), p.ShareEpoch)
}

// tokenLabels maps token ids to labels.
func (a *API) tokenLabels(ctx context.Context) (map[int64]string, error) {
	toks, err := a.deps.DB.ListTokens(ctx)
	if err != nil {
		return nil, err
	}
	m := make(map[int64]string, len(toks))
	for _, t := range toks {
		m[t.ID] = t.Label
	}
	return m, nil
}

func account(labels map[int64]string, id *int64) string {
	if id == nil {
		return "owner"
	}
	return labels[*id]
}

func (a *API) buildPage(ctx context.Context, p db.Page, labels map[int64]string, count bool) (pageOut, error) {
	out := pageOut{
		Slug: p.Slug, URL: a.pageURL(p.Slug), Version: p.CurrentVersion, Title: p.Title,
		ShareMode: p.ShareMode, ExpiresAt: ts(p.ExpiresAt), IdleExempt: p.IdleExempt,
		TrashedAt: ts(p.TrashedAt), TrashReason: p.TrashReason,
		Account: account(labels, p.CreatedByToken), CreatedAt: tsv(p.CreatedAt), UpdatedAt: tsv(p.UpdatedAt),
	}
	if p.ShareMode == db.ShareLink {
		out.SecretURL = a.secretURL(p)
		out.ShareExpiresAt = ts(p.ShareExpiresAt)
	}
	out.ViewsTotal, out.LastViewedAt, out.ViewerComments = p.ViewsTotal, ts(p.LastViewedAt), p.ViewerComments
	v30, err := a.deps.DB.ViewsSince(ctx, p.ID, stats.Day(a.deps.Now().AddDate(0, 0, -29)))
	if err != nil {
		return out, err
	}
	out.Views30d = v30
	tags, err := a.deps.DB.ListPageTags(ctx, p.ID)
	if err != nil {
		return out, err
	}
	if tags == nil {
		tags = []string{}
	}
	out.Tags = tags
	if p.CurrentVersion > 0 {
		v, err := a.deps.DB.GetVersion(ctx, p.ID, p.CurrentVersion)
		if err != nil {
			return out, err
		}
		out.Kind, out.SizeBytes = v.Kind, v.SizeBytes
		if out.VersionsBytes, err = a.deps.DB.VersionsUsage(ctx, p.ID); err != nil {
			return out, err
		}
	}
	out.Allow = strings.Fields(p.Allow)
	if out.Allow == nil {
		out.Allow = []string{}
	}
	n, b, err := a.deps.DB.PageFilesUsage(ctx, p.ID)
	if err != nil {
		return out, err
	}
	out.Files = a.filesOut(p, n, b)
	if count {
		n, err := a.deps.DB.CountVersions(ctx, p.ID)
		if err != nil {
			return out, err
		}
		out.VersionsCount = &n
	}
	return out, nil
}

// respondPage reloads the page and writes it with the given status.
func (a *API) respondPage(w http.ResponseWriter, r *http.Request, status int, id int64) {
	p, err := a.deps.DB.GetPageByID(r.Context(), id)
	if err != nil {
		a.internal(w, err)
		return
	}
	labels, err := a.tokenLabels(r.Context())
	if err != nil {
		a.internal(w, err)
		return
	}
	out, err := a.buildPage(r.Context(), p, labels, true)
	if err != nil {
		a.internal(w, err)
		return
	}
	writeJSON(w, status, out)
}

// --- shared validation ---

var (
	tagRe  = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)
	slugRe = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,38}[a-z0-9])?$`)
	daysRe = regexp.MustCompile(`^([0-9]{1,4})d$`)
)

// normTags validates, dedupes and sorts tags.
func normTags(in []string) ([]string, *apiErr) {
	seen := map[string]bool{}
	out := []string{}
	for _, t := range in {
		if !tagRe.MatchString(t) {
			return nil, invalid("invalid_tags", "tag "+strconv.Quote(t)+" must match ^[a-z0-9][a-z0-9-]{0,31}$")
		}
		if !seen[t] {
			seen[t] = true
			out = append(out, t)
		}
	}
	sort.Strings(out)
	return out, nil
}

func sameStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// parseExpiry reads "<n>d" or an RFC3339 time in the future (unix seconds).
func (a *API) parseExpiry(s string) (int64, *apiErr) {
	now := a.deps.Now()
	if m := daysRe.FindStringSubmatch(s); m != nil {
		n, _ := strconv.Atoi(m[1])
		if n < 1 {
			return 0, invalid("invalid_expire", "expiry must be at least 1d")
		}
		return now.Add(time.Duration(n) * 24 * time.Hour).Unix(), nil
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return 0, invalid("invalid_expire", `expiry must be "<n>d" or an RFC3339 time`)
	}
	if !t.After(now) {
		return 0, invalid("invalid_expire", "expiry is in the past")
	}
	return t.Unix(), nil
}

func validMode(m string) bool {
	switch m {
	case db.SharePrivate, db.ShareLink, db.SharePassword, db.SharePublic:
		return true
	}
	return false
}

// sharePatch computes the page change for a share request. changed is false
// when nothing differs (no epoch bump).
func sharePatch(p db.Page, mode string, password *string, rotate bool) (patch db.PagePatch, changed bool, e *apiErr) {
	if !validMode(mode) {
		return patch, false, invalid("invalid_share", "mode must be private, link, password or public")
	}
	have := password != nil && *password != ""
	switch {
	case mode == db.SharePassword && have && mode == p.ShareMode && !rotate && p.PasswordHash != "":
		// Same password again: nothing to change, keep epoch and hash.
		if ok, err := auth.VerifyPassword(*password, p.PasswordHash); err == nil && ok {
			return patch, false, nil
		}
		h, err := auth.HashPassword(*password)
		if err != nil {
			return patch, false, &apiErr{http.StatusInternalServerError, "internal", "hash failed"}
		}
		patch.PasswordHash = &h
	case mode == db.SharePassword && have:
		h, err := auth.HashPassword(*password)
		if err != nil {
			return patch, false, &apiErr{http.StatusInternalServerError, "internal", "hash failed"}
		}
		patch.PasswordHash = &h
	case mode == db.SharePassword:
		if p.ShareMode != db.SharePassword || p.PasswordHash == "" {
			return patch, false, invalid("invalid_password", "password mode needs a password")
		}
	case password != nil:
		return patch, false, invalid("invalid_password", "password only applies to mode password")
	default:
		if p.PasswordHash != "" {
			empty := ""
			patch.PasswordHash = &empty
		}
	}
	changed = mode != p.ShareMode || have || rotate
	if changed {
		patch.ShareMode = &mode
		patch.BumpEpoch = true
	}
	return patch, changed, nil
}

func randomSlug() (string, error) {
	const alpha = "abcdefghijklmnopqrstuvwxyz0123456789"
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	for i := range b {
		b[i] = alpha[int(b[i])%len(alpha)]
	}
	return string(b), nil
}
