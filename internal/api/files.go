package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/ianwijma/personal-artifact/internal/auth"
	"github.com/ianwijma/personal-artifact/internal/db"
	"github.com/ianwijma/personal-artifact/internal/filestore"
)

func (a *API) fileStore() *filestore.Store {
	return &filestore.Store{Config: a.deps.Config, DB: a.deps.DB, Blob: a.deps.Blob, BlobMu: a.deps.BlobMu}
}

// --- page settings: server features (D47) and file storage limits (D46) ---

// normAllow validates, dedupes and sorts server features.
func normAllow(in []string) ([]string, *apiErr) {
	seen := map[string]bool{}
	out := []string{}
	for _, s := range in {
		known := false
		for _, p := range db.Permissions {
			known = known || p == s
		}
		if !known {
			return nil, invalid("invalid_allow", "unknown feature "+strconv.Quote(s)+" (known: "+strings.Join(db.Permissions, ", ")+")")
		}
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	sort.Strings(out)
	return out, nil
}

// limitMB reads one limit field: absent = leave alone, null = server default,
// else a whole number of MB.
func limitMB(raw json.RawMessage, field string) (set *int64, clear bool, e *apiErr) {
	if raw == nil {
		return nil, false, nil
	}
	if string(raw) == "null" {
		return nil, true, nil
	}
	var n int64
	if err := json.Unmarshal(raw, &n); err != nil || n < 1 || n > filestore.MaxLimitMB {
		return nil, false, invalid("invalid_limit", fmt.Sprintf("%s must be a whole number of MB from 1 to %d, or null for the server default", field, filestore.MaxLimitMB))
	}
	return &n, false, nil
}

func sameLimit(cur, set *int64, clear bool) bool {
	if clear {
		return cur == nil
	}
	return set == nil || (cur != nil && *cur == *set)
}

// settingsPatch adds the permission and file limit changes to patch and
// reports whether anything differs from p.
func settingsPatch(p db.Page, allow *[]string, maxFile, maxPage json.RawMessage, patch *db.PagePatch) (changed bool, e *apiErr) {
	if allow != nil {
		list, e := normAllow(*allow)
		if e != nil {
			return false, e
		}
		if s := strings.Join(list, " "); s != p.Allow {
			patch.Allow, changed = &s, true
		}
	}
	fSet, fClear, e := limitMB(maxFile, "files_max_file_mb")
	if e != nil {
		return false, e
	}
	pSet, pClear, e := limitMB(maxPage, "files_max_page_mb")
	if e != nil {
		return false, e
	}
	if !sameLimit(p.FilesMaxFileMB, fSet, fClear) {
		patch.FilesMaxFileMB, patch.ClearFilesMaxFileMB, changed = fSet, fClear, true
	}
	if !sameLimit(p.FilesMaxPageMB, pSet, pClear) {
		patch.FilesMaxPageMB, patch.ClearFilesMaxPageMB, changed = pSet, pClear, true
	}
	return changed, nil
}

// filesOut is the file storage summary of a page.
type filesOut struct {
	Enabled   bool  `json:"enabled"` // the page may store files (D47)
	Count     int64 `json:"count"`
	Bytes     int64 `json:"bytes"`
	MaxFileMB int64 `json:"max_file_mb"`
	MaxPageMB int64 `json:"max_page_mb"`
	// Custom*: the page has its own limit; false = the server default applies.
	CustomFileLimit bool `json:"custom_file_limit"`
	CustomPageLimit bool `json:"custom_page_limit"`
}

func (a *API) filesOut(p db.Page, count, bytes int64) filesOut {
	fmb, pmb := filestore.LimitsMB(a.deps.Config, p)
	return filesOut{Enabled: p.Allows(db.PermFiles), Count: count, Bytes: bytes, MaxFileMB: fmb, MaxPageMB: pmb,
		CustomFileLimit: p.FilesMaxFileMB != nil, CustomPageLimit: p.FilesMaxPageMB != nil}
}

// --- stored files ---

// listFiles handles GET /pages/{slug}/files.
func (a *API) listFiles(w http.ResponseWriter, r *http.Request) {
	p, ok := a.loadPage(w, r)
	if !ok {
		return
	}
	files, err := a.deps.DB.ListPageFiles(r.Context(), p.ID)
	if err != nil {
		a.internal(w, err)
		return
	}
	var used int64
	for _, f := range files {
		used += f.Size
	}
	writeJSON(w, http.StatusOK, struct {
		Files []filestore.Item `json:"files"`
		filesOut
	}{filestore.ToItems(files), a.filesOut(p, int64(len(files)), used)})
}

// getFile handles GET /pages/{slug}/files/{name}: the bytes, always as a
// download. The content was written by page code (any visitor), so it is never
// rendered on this origin: attachment, sandbox, nosniff.
func (a *API) getFile(w http.ResponseWriter, r *http.Request) {
	p, ok := a.loadPage(w, r)
	if !ok {
		return
	}
	f, err := a.deps.DB.GetPageFile(r.Context(), p.ID, r.PathValue("name"))
	if errors.Is(err, db.ErrNotFound) {
		auth.WriteError(w, http.StatusNotFound, "not_found", "no such file")
		return
	}
	if err != nil {
		a.internal(w, err)
		return
	}
	rc, err := a.fileStore().Open(r.Context(), f)
	if err != nil {
		a.internal(w, err)
		return
	}
	defer rc.Close()
	h := w.Header()
	h.Set("Content-Type", f.ContentType)
	h.Set("Content-Disposition", `attachment; filename="`+f.Name+`"`) // the name rule allows no quote or control character
	h.Set("Content-Security-Policy", "sandbox; default-src 'none'")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "private, no-cache")
	h.Set("ETag", `"`+f.BlobSHA256+`"`)
	http.ServeContent(w, r, "", time.Unix(f.UpdatedAt, 0), rc)
}

// putFile handles PUT /pages/{slug}/files/{name}: the body is the file.
func (a *API) putFile(w http.ResponseWriter, r *http.Request) {
	p, ok := a.loadPage(w, r)
	if !ok {
		return
	}
	f, e, err := a.fileStore().Put(r.Context(), p, r.PathValue("name"), r.Header.Get("Content-Type"), r.Body)
	if e != nil {
		(&apiErr{e.Status, e.Code, e.Msg}).write(w)
		return
	}
	if err != nil {
		a.internal(w, err)
		return
	}
	a.audit(r, "file.put", p, map[string]any{"name": f.Name, "size": f.Size})
	writeJSON(w, http.StatusOK, filestore.ToItem(f))
}

// deleteFile handles DELETE /pages/{slug}/files/{name}.
func (a *API) deleteFile(w http.ResponseWriter, r *http.Request) {
	p, ok := a.loadPage(w, r)
	if !ok {
		return
	}
	err := a.deps.DB.DeletePageFile(r.Context(), p.ID, r.PathValue("name"))
	if errors.Is(err, db.ErrNotFound) {
		auth.WriteError(w, http.StatusNotFound, "not_found", "no such file")
		return
	}
	if err != nil {
		a.internal(w, err)
		return
	}
	a.audit(r, "file.delete", p, map[string]any{"name": r.PathValue("name")})
	w.WriteHeader(http.StatusNoContent)
}

// clearFiles handles DELETE /pages/{slug}/files: removes every stored file.
func (a *API) clearFiles(w http.ResponseWriter, r *http.Request) {
	p, ok := a.loadPage(w, r)
	if !ok {
		return
	}
	n, err := a.deps.DB.ClearPageFiles(r.Context(), p.ID)
	if err != nil {
		a.internal(w, err)
		return
	}
	if n > 0 {
		a.audit(r, "file.clear", p, map[string]any{"files": n})
	}
	w.WriteHeader(http.StatusNoContent)
}

// --- published files (file explorer) ---

// versionFiles handles GET /pages/{slug}/versions/{n}/files: the files of a
// published version (n or "current").
func (a *API) versionFiles(w http.ResponseWriter, r *http.Request) {
	p, ok := a.loadPage(w, r)
	if !ok {
		return
	}
	n := p.CurrentVersion
	if s := r.PathValue("n"); s != "current" {
		var err error
		if n, err = strconv.ParseInt(s, 10, 64); err != nil {
			auth.WriteError(w, http.StatusNotFound, "not_found", "no such version")
			return
		}
	}
	v, err := a.deps.DB.GetVersion(r.Context(), p.ID, n)
	if errors.Is(err, db.ErrNotFound) {
		auth.WriteError(w, http.StatusNotFound, "not_found", "no such version")
		return
	}
	if err != nil {
		a.internal(w, err)
		return
	}
	files, err := a.deps.DB.ListVersionFiles(r.Context(), v.ID)
	if err != nil {
		a.internal(w, err)
		return
	}
	type fileOut struct {
		Path        string `json:"path"`
		Size        int64  `json:"size"`
		ContentType string `json:"content_type"`
		Role        string `json:"role"`
	}
	out := make([]fileOut, 0, len(files))
	for _, f := range files {
		out = append(out, fileOut{f.Path, f.Size, f.ContentType, f.Role})
	}
	writeJSON(w, http.StatusOK, map[string]any{"version": v.Number, "entry": v.Entry, "size_bytes": v.SizeBytes, "files": out})
}
