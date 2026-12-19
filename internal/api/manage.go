package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/ianwijma/personal-artifact/internal/auth"
	"github.com/ianwijma/personal-artifact/internal/db"
)

func decodeBody(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(v); err != nil {
		invalid("invalid_body", "body must be valid JSON").write(w)
		return false
	}
	return true
}

// patchPage handles PATCH /pages/{slug}.
func (a *API) patchPage(w http.ResponseWriter, r *http.Request) {
	p, ok := a.loadPage(w, r)
	if !ok {
		return
	}
	var body struct {
		Title      *string         `json:"title"`
		Tags       *[]string       `json:"tags"`
		ExpiresAt  json.RawMessage `json:"expires_at"`
		IdleExempt *bool           `json:"idle_exempt"`

		Allow          *[]string       `json:"allow"`             // app permissions (D44)
		FilesMaxFileMB json.RawMessage `json:"files_max_file_mb"` // MB, null = server default (D46)
		FilesMaxPageMB json.RawMessage `json:"files_max_page_mb"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	patch := db.PagePatch{IdleExempt: body.IdleExempt, UpdatedByToken: tokenID(r)}
	if _, e := settingsPatch(p, body.Allow, body.FilesMaxFileMB, body.FilesMaxPageMB, &patch); e != nil {
		e.write(w)
		return
	}
	if body.Title != nil {
		if *body.Title == "" || utf8.RuneCountInString(*body.Title) > maxTitleRunes {
			invalid("invalid_title", "title must be 1-200 characters").write(w)
			return
		}
		patch.Title = body.Title
	}
	var tags []string
	if body.Tags != nil {
		var e *apiErr
		if tags, e = normTags(*body.Tags); e != nil {
			e.write(w)
			return
		}
	}
	if body.ExpiresAt != nil {
		if string(body.ExpiresAt) == "null" {
			patch.ClearExpiresAt = true
		} else {
			var s string
			if err := json.Unmarshal(body.ExpiresAt, &s); err != nil {
				invalid("invalid_expire", "expires_at must be a string or null").write(w)
				return
			}
			at, e := a.parseExpiry(s)
			if e != nil {
				e.write(w)
				return
			}
			patch.ExpiresAt = &at
		}
	}
	before, err := a.capture(r.Context(), p)
	if err != nil {
		a.internal(w, err)
		return
	}
	if err := a.deps.DB.UpdatePage(r.Context(), p.ID, patch); err != nil {
		a.internal(w, err)
		return
	}
	if body.Tags != nil {
		if err := a.deps.DB.SetPageTags(r.Context(), p.ID, tags); err != nil {
			a.internal(w, err)
			return
		}
	}
	a.auditChange(r, "page.update", before, p.ID, nil)
	a.respondPage(w, r, http.StatusOK, p.ID)
}

// rollback handles POST /pages/{slug}/rollback: a new version copying version n.
func (a *API) rollback(w http.ResponseWriter, r *http.Request) {
	p, ok := a.loadPage(w, r)
	if !ok {
		return
	}
	var body struct {
		To *int64 `json:"to"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	if body.To == nil {
		invalid("invalid_body", "to is required").write(w)
		return
	}
	ctx := r.Context()
	src, err := a.deps.DB.GetVersion(ctx, p.ID, *body.To)
	if errors.Is(err, db.ErrNotFound) {
		auth.WriteError(w, http.StatusNotFound, "not_found", "no such version")
		return
	}
	if err != nil {
		a.internal(w, err)
		return
	}
	files, err := a.deps.DB.ListVersionFiles(ctx, src.ID)
	if err != nil {
		a.internal(w, err)
		return
	}
	nv := src
	nv.TokenID = tokenID(r)
	_, v, err := a.deps.DB.PublishVersion(ctx, db.PublishParams{PageID: p.ID, TokenID: tokenID(r), Version: nv, Files: files})
	if err != nil {
		a.internal(w, err)
		return
	}
	a.audit(r, "page.rollback", p, map[string]any{"from": p.CurrentVersion, "to": *body.To, "version": v.Number})
	a.deps.Broker.Emit(p.ID, v.Number)
	labels, err := a.tokenLabels(ctx)
	if err != nil {
		a.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, a.versionOut(v, labels, v.Number))
}

// share handles PUT /pages/{slug}/share.
func (a *API) share(w http.ResponseWriter, r *http.Request) {
	p, ok := a.loadPage(w, r)
	if !ok {
		return
	}
	var body struct {
		Mode     string          `json:"mode"`
		Password *string         `json:"password"`
		Rotate   bool            `json:"rotate"`
		Expire   json.RawMessage `json:"expire"` // "7d" | RFC3339 | null (link mode only)

		ViewerComments *bool `json:"viewer_comments"` // D19
	}
	if !decodeBody(w, r, &body) {
		return
	}
	patch, changed, e := sharePatch(p, body.Mode, body.Password, body.Rotate)
	if e != nil {
		e.write(w)
		return
	}
	// Share link expiry (spec section 17): link mode only. Leaving link mode
	// clears it; rotate keeps it unless a new one is given. An expiry change on
	// its own does not bump the epoch.
	expireChanged := false
	switch {
	case body.Expire != nil && string(body.Expire) != "null":
		var s string
		if err := json.Unmarshal(body.Expire, &s); err != nil {
			invalid("invalid_expire", "expire must be a string or null").write(w)
			return
		}
		if body.Mode != db.ShareLink {
			invalid("invalid_expire", "expire only applies to link mode").write(w)
			return
		}
		at, e := a.parseExpiry(s)
		if e != nil {
			e.write(w)
			return
		}
		patch.ShareExpiresAt, expireChanged = &at, true
	case body.Mode != db.ShareLink && p.ShareExpiresAt != nil,
		body.Mode == db.ShareLink && body.Expire != nil && p.ShareExpiresAt != nil: // explicit null
		patch.ClearShareExpiresAt, expireChanged = true, true
	}
	vcChanged := body.ViewerComments != nil && *body.ViewerComments != p.ViewerComments
	if vcChanged {
		patch.ViewerComments = body.ViewerComments
	}
	if changed || expireChanged || vcChanged {
		before, err := a.capture(r.Context(), p)
		if err != nil {
			a.internal(w, err)
			return
		}
		patch.UpdatedByToken = tokenID(r)
		if err := a.deps.DB.UpdatePage(r.Context(), p.ID, patch); err != nil {
			a.internal(w, err)
			return
		}
		a.auditChange(r, "page.share", before, p.ID, nil)
		if p, err = a.deps.DB.GetPageByID(r.Context(), p.ID); err != nil {
			a.internal(w, err)
			return
		}
	}
	out := map[string]any{"mode": p.ShareMode, "url": a.pageURL(p.Slug), "viewer_comments": p.ViewerComments}
	if p.ShareMode == db.ShareLink {
		out["secret_url"] = a.secretURL(p)
		out["share_expires_at"] = ts(p.ShareExpiresAt)
	}
	writeJSON(w, http.StatusOK, out)
}

// deletePage trashes a page; with ?purge=true it purges an already trashed one.
func (a *API) deletePage(w http.ResponseWriter, r *http.Request) {
	p, ok := a.loadPage(w, r)
	if !ok {
		return
	}
	if r.URL.Query().Get("purge") == "true" {
		if p.TrashedAt == nil {
			auth.WriteError(w, http.StatusConflict, "conflict", "page must be in the trash before it can be purged")
			return
		}
		if err := a.deps.DB.DeletePage(r.Context(), p.ID); err != nil {
			a.internal(w, err)
			return
		}
		a.audit(r, "page.purge", db.Page{Slug: p.Slug}, map[string]any{"title": p.Title})
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if p.TrashedAt == nil {
		if err := a.deps.DB.TrashPage(r.Context(), p.ID, db.TrashManual); err != nil {
			a.internal(w, err)
			return
		}
		a.audit(r, "page.trash", p, map[string]any{"reason": db.TrashManual})
	}
	a.respondPage(w, r, http.StatusOK, p.ID)
}

// restore handles POST /pages/{slug}/restore.
func (a *API) restore(w http.ResponseWriter, r *http.Request) {
	p, ok := a.loadPage(w, r)
	if !ok {
		return
	}
	err := a.deps.DB.RestoreTrashedPage(r.Context(), p.ID)
	if errors.Is(err, db.ErrNotFound) {
		auth.WriteError(w, http.StatusConflict, "conflict", "page is not in the trash")
		return
	}
	if err != nil {
		a.internal(w, err)
		return
	}
	a.audit(r, "page.restore", p, nil)
	a.respondPage(w, r, http.StatusOK, p.ID)
}

// --- tokens (owner session only) ---

type tokenOut struct {
	ID         int64   `json:"id"`
	Label      string  `json:"label"`
	Prefix     string  `json:"prefix"`
	CreatedAt  string  `json:"created_at"`
	LastUsedAt *string `json:"last_used_at"`
	RevokedAt  *string `json:"revoked_at"`
}

func toTokenOut(t db.Token) tokenOut {
	return tokenOut{ID: t.ID, Label: t.Label, Prefix: t.Prefix, CreatedAt: tsv(t.CreatedAt),
		LastUsedAt: ts(t.LastUsedAt), RevokedAt: ts(t.RevokedAt)}
}

func (a *API) listTokens(w http.ResponseWriter, r *http.Request) {
	toks, err := a.deps.DB.ListTokens(r.Context())
	if err != nil {
		a.internal(w, err)
		return
	}
	out := make([]tokenOut, 0, len(toks))
	for _, t := range toks {
		out = append(out, toTokenOut(t))
	}
	writeJSON(w, http.StatusOK, map[string]any{"tokens": out})
}

func (a *API) createToken(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Label string `json:"label"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	label := strings.TrimSpace(body.Label)
	if label == "" || utf8.RuneCountInString(label) > 64 {
		invalid("invalid_label", "label must be 1-64 characters").write(w)
		return
	}
	ctx := r.Context()
	if _, err := a.deps.DB.GetTokenByLabel(ctx, label); err == nil {
		auth.WriteError(w, http.StatusConflict, "conflict", "a token with this label exists")
		return
	}
	plain, err := auth.CreateToken(ctx, a.deps.DB, label)
	if err != nil {
		a.internal(w, err)
		return
	}
	t, err := a.deps.DB.GetTokenByLabel(ctx, label)
	if err != nil {
		a.internal(w, err)
		return
	}
	a.audit(r, "token.create", db.Page{}, map[string]any{"label": label})
	writeJSON(w, http.StatusCreated, struct {
		tokenOut
		Token string `json:"token"`
	}{toTokenOut(t), plain})
}

func (a *API) revokeToken(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		auth.WriteError(w, http.StatusNotFound, "not_found", "no such token")
		return
	}
	toks, err := a.deps.DB.ListTokens(r.Context())
	if err != nil {
		a.internal(w, err)
		return
	}
	for _, t := range toks {
		if t.ID == id {
			if err := a.deps.DB.RevokeToken(r.Context(), t.Label); err != nil {
				a.internal(w, err)
				return
			}
			if t.RevokedAt == nil {
				a.audit(r, "token.revoke", db.Page{}, map[string]any{"label": t.Label})
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
	}
	auth.WriteError(w, http.StatusNotFound, "not_found", "no such token")
}
