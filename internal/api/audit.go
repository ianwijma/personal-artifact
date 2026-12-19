package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"sort"
	"strconv"
	"strings"

	"github.com/ianwijma/personal-artifact/internal/auth"
	"github.com/ianwijma/personal-artifact/internal/db"
)

// Audit log (D52): one entry per owner-side change. Never store passwords,
// secret values, data values or token values in details.

// actor names who made the request: "web" for the owner session, else
// "token:<label>".
func actor(r *http.Request) string {
	id, ok := auth.IdentityFrom(r.Context())
	switch {
	case !ok:
		return "unknown"
	case id.Owner:
		return db.ActorWeb
	}
	return "token:" + id.TokenLabel
}

// audit records one entry for page p (zero Page = no page; ID 0 with a slug =
// a purged page). A failure is logged and never fails the request.
func (a *API) audit(r *http.Request, action string, p db.Page, details map[string]any) {
	if details == nil {
		details = map[string]any{}
	}
	b, err := json.Marshal(details)
	if err == nil {
		e := db.AuditEntry{At: a.deps.Now().Unix(), Actor: actor(r), Action: action, Slug: p.Slug, Details: string(b)}
		if p.ID != 0 {
			id := p.ID
			e.PageID = &id
		}
		// Detached context: the entry is written even if the client went away.
		err = a.deps.DB.InsertAudit(context.WithoutCancel(r.Context()), e)
	}
	if err != nil {
		a.deps.Logger.Error("audit", "action", action, "slug", p.Slug, "err", err)
	}
}

// settings is the audited view of a page's settings. Never the password hash.
func (a *API) settings(ctx context.Context, p db.Page) (map[string]any, error) {
	tags, err := a.deps.DB.ListPageTags(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	if tags == nil {
		tags = []string{}
	}
	allow := strings.Fields(p.Allow)
	if allow == nil {
		allow = []string{}
	}
	return map[string]any{
		"title": p.Title, "tags": tags, "expires_at": ts(p.ExpiresAt), "idle_exempt": p.IdleExempt,
		"share_mode": p.ShareMode, "share_expires_at": ts(p.ShareExpiresAt), "viewer_comments": p.ViewerComments,
		"allow": allow, "files_max_file_mb": p.FilesMaxFileMB, "files_max_page_mb": p.FilesMaxPageMB,
	}, nil
}

// diffSettings adds {"old","new"} for every setting that differs, plus
// "password" (set, changed, removed) and "rotated" from the share state.
func diffSettings(details map[string]any, before db.Page, old map[string]any, after db.Page, cur map[string]any) {
	for k, nv := range cur {
		if ov := old[k]; !reflect.DeepEqual(norm(ov), norm(nv)) {
			details[k] = map[string]any{"old": norm(ov), "new": norm(nv)}
		}
	}
	switch {
	case before.PasswordHash == after.PasswordHash:
	case before.PasswordHash == "":
		details["password"] = "set"
	case after.PasswordHash == "":
		details["password"] = "removed"
	default:
		details["password"] = "changed"
	}
	if before.ID != 0 && after.ShareEpoch != before.ShareEpoch && after.ShareMode == before.ShareMode && details["password"] == nil {
		details["rotated"] = true
	}
}

// norm turns pointers into values (nil stays nil) so values compare and print plainly.
func norm(v any) any {
	switch x := v.(type) {
	case *string:
		if x == nil {
			return nil
		}
		return *x
	case *int64:
		if x == nil {
			return nil
		}
		return *x
	}
	return v
}

// pageState is a page with its audited settings, captured before a change.
type pageState struct {
	page db.Page
	set  map[string]any
}

func (a *API) capture(ctx context.Context, p db.Page) (pageState, error) {
	s, err := a.settings(ctx, p)
	return pageState{p, s}, err
}

// auditChange reloads the page, diffs it against before and records action
// when something differs (or extra is not empty).
func (a *API) auditChange(r *http.Request, action string, before pageState, id int64, extra map[string]any) {
	details := map[string]any{}
	for k, v := range extra {
		details[k] = v
	}
	after, err := a.deps.DB.GetPageByID(context.WithoutCancel(r.Context()), id)
	if err != nil {
		a.deps.Logger.Error("audit", "action", action, "err", err)
		return
	}
	cur, err := a.settings(context.WithoutCancel(r.Context()), after)
	if err != nil {
		a.deps.Logger.Error("audit", "action", action, "err", err)
		return
	}
	diffSettings(details, before.page, before.set, after, cur)
	if len(details) > 0 {
		a.audit(r, action, after, details)
	}
}

// --- GET /api/v1/audit ---

type auditOut struct {
	ID      int64           `json:"id"`
	At      string          `json:"at"`
	Actor   string          `json:"actor"`
	Action  string          `json:"action"`
	Slug    string          `json:"slug"`
	Details json.RawMessage `json:"details"`
	Summary string          `json:"summary"` // details as short text
}

func (a *API) listAudit(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := db.AuditQuery{Slug: q.Get("slug"), Limit: 50}
	if s := q.Get("limit"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n < 1 {
			invalid("invalid_limit", "limit must be a positive integer").write(w)
			return
		}
		f.Limit = min(n, 500)
	}
	if s := q.Get("before"); s != "" {
		n, err := strconv.ParseInt(s, 10, 64)
		if err != nil || n < 1 {
			invalid("invalid_cursor", "before must be an entry id").write(w)
			return
		}
		f.Before = n
	}
	limit := f.Limit
	f.Limit++
	rows, err := a.deps.DB.ListAudit(r.Context(), f)
	if err != nil {
		a.internal(w, err)
		return
	}
	var next *int64
	if len(rows) > limit {
		rows = rows[:limit]
		id := rows[limit-1].ID
		next = &id
	}
	out := make([]auditOut, 0, len(rows))
	for _, e := range rows {
		out = append(out, auditOut{ID: e.ID, At: tsv(e.At), Actor: e.Actor, Action: e.Action, Slug: e.Slug,
			Details: json.RawMessage(e.Details), Summary: Summarize(e.Details)})
	}
	writeJSON(w, http.StatusOK, map[string]any{"entries": out, "next_before": next})
}

// Summarize prints a details object as short text: "share_mode private→public, version 3".
func Summarize(details string) string {
	var m map[string]any
	if json.Unmarshal([]byte(details), &m) != nil {
		return details
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		v := m[k]
		if c, ok := v.(map[string]any); ok && len(c) == 2 {
			if ov, ok1 := c["old"]; ok1 {
				if nv, ok2 := c["new"]; ok2 {
					parts = append(parts, k+" "+plain(ov)+"→"+plain(nv))
					continue
				}
			}
		}
		parts = append(parts, k+" "+plain(v))
	}
	return strings.Join(parts, ", ")
}

func plain(v any) string {
	switch x := v.(type) {
	case nil:
		return "none"
	case string:
		if x == "" {
			return `""`
		}
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case []any:
		if len(x) == 0 {
			return "[]"
		}
		s := make([]string, len(x))
		for i, e := range x {
			s[i] = plain(e)
		}
		return strings.Join(s, ",")
	}
	return fmt.Sprint(v)
}
