package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"unicode/utf8"

	"github.com/ianwijma/personal-artifact/internal/auth"
	"github.com/ianwijma/personal-artifact/internal/db"
	"github.com/ianwijma/personal-artifact/internal/ingest"
)

const maxTitleRunes = 200

type publishMeta struct {
	ID       string          `json:"id"`
	Slug     json.RawMessage `json:"slug"` // rejected; kept only to detect old callers (any presence, also null)
	Title    *string         `json:"title"`
	Tags     *[]string       `json:"tags"`
	Expire   *string         `json:"expire"`
	Share    *string         `json:"share"`
	Password *string         `json:"password"`

	Allow          *[]string       `json:"allow"`             // app permissions (D44)
	FilesMaxFileMB json.RawMessage `json:"files_max_file_mb"` // MB, null = server default (D46)
	FilesMaxPageMB json.RawMessage `json:"files_max_page_mb"`
}

// publish handles POST /api/v1/publish.
func (a *API) publish(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	cfg := a.deps.Config
	maxBytes := int64(cfg.MaxUploadMB) << 20
	r.Body = http.MaxBytesReader(w, r.Body, maxBytes+(1<<20))
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			auth.WriteError(w, http.StatusRequestEntityTooLarge, "too_large", "upload exceeds the size limit")
			return
		}
		invalid("invalid_request", "expected multipart form with meta and archive").write(w)
		return
	}
	defer r.MultipartForm.RemoveAll()

	// meta: a form value or a file part.
	var metaRaw []byte
	if v := r.MultipartForm.Value["meta"]; len(v) > 0 {
		metaRaw = []byte(v[0])
	} else if fh := r.MultipartForm.File["meta"]; len(fh) > 0 {
		f, err := fh[0].Open()
		if err == nil {
			metaRaw, _ = io.ReadAll(io.LimitReader(f, 1<<20))
			f.Close()
		}
	}
	var meta publishMeta
	if len(metaRaw) > 0 {
		if err := json.Unmarshal(metaRaw, &meta); err != nil {
			invalid("invalid_meta", "meta is not valid JSON").write(w)
			return
		}
	}

	// Validate meta.
	var tags []string
	if meta.Tags != nil {
		var e *apiErr
		if tags, e = normTags(*meta.Tags); e != nil {
			e.write(w)
			return
		}
	}
	if meta.Title != nil && (*meta.Title == "" || utf8.RuneCountInString(*meta.Title) > maxTitleRunes) {
		invalid("invalid_title", "title must be 1-200 characters").write(w)
		return
	}
	var expiresAt int64
	never := false
	if meta.Expire != nil {
		if *meta.Expire == "never" {
			never = true
		} else {
			var e *apiErr
			if expiresAt, e = a.parseExpiry(*meta.Expire); e != nil {
				e.write(w)
				return
			}
		}
	}
	if len(meta.Slug) > 0 {
		invalid("invalid_meta", "meta.slug is not accepted; the server gives the page ID. To update a page pass its ID as id").write(w)
		return
	}

	// Existing page? Only when an id is given; unknown id never creates.
	var page db.Page
	exists := false
	slug := meta.ID
	if slug != "" {
		p, err := a.deps.DB.GetPageBySlug(ctx, slug)
		switch {
		case err == nil:
			if p.TrashedAt != nil {
				auth.WriteError(w, http.StatusConflict, "slug_trashed", "page is in the trash; restore or purge it first")
				return
			}
			page, exists = p, true
		case errors.Is(err, db.ErrNotFound):
			auth.WriteError(w, http.StatusNotFound, "not_found", "no page with that id")
			return
		default:
			a.internal(w, err)
			return
		}
	} else {
		for i := 0; ; i++ {
			s, err := randomSlug()
			if err != nil {
				a.internal(w, err)
				return
			}
			if _, err := a.deps.DB.GetPageBySlug(ctx, s); errors.Is(err, db.ErrNotFound) {
				slug = s
				break
			} else if err != nil {
				a.internal(w, err)
				return
			}
			if i > 10 {
				a.internal(w, errors.New("no free random slug"))
				return
			}
		}
	}

	// Share change (first publish: from the private default; later: only when present).
	var patch db.PagePatch
	shareChanged := false
	base := page
	if !exists {
		base = db.Page{ShareMode: db.SharePrivate}
	}
	if meta.Share != nil {
		var e *apiErr
		if patch, shareChanged, e = sharePatch(base, *meta.Share, meta.Password, false); e != nil {
			e.write(w)
			return
		}
	} else if meta.Password != nil {
		if !exists || page.ShareMode != db.SharePassword {
			invalid("invalid_password", "password needs share=password").write(w)
			return
		}
		var e *apiErr
		if patch, shareChanged, e = sharePatch(page, db.SharePassword, meta.Password, false); e != nil {
			e.write(w)
			return
		}
	}
	if shareChanged && patch.ShareMode != nil && *patch.ShareMode != db.ShareLink {
		patch.ClearShareExpiresAt = true // switching away from link mode clears the link expiry
	}
	// Permissions and file limits: page settings like share; only what is given changes.
	settingsChanged, e := settingsPatch(base, meta.Allow, meta.FilesMaxFileMB, meta.FilesMaxPageMB, &patch)
	if e != nil {
		e.write(w)
		return
	}
	if never {
		patch.ClearExpiresAt = true
		t := true
		patch.IdleExempt = &t
	} else if meta.Expire != nil {
		patch.ExpiresAt = &expiresAt
	}

	// Archive.
	fh := r.MultipartForm.File["archive"]
	if len(fh) == 0 {
		invalid("invalid_archive", "missing archive part").write(w)
		return
	}
	f, err := fh[0].Open()
	if err != nil {
		a.internal(w, err)
		return
	}
	defer f.Close()
	// Keep blob GC out until the publish tx has committed.
	a.deps.BlobMu.RLock()
	defer a.deps.BlobMu.RUnlock()
	res, err := ingest.Process(ctx, a.deps.Blob, f, ingest.Options{MaxBytes: maxBytes, MaxFiles: cfg.MaxFiles, Slug: slug})
	if err != nil {
		var ie *ingest.Error
		if errors.As(err, &ie) {
			auth.WriteError(w, ie.Status(), ie.Code, ie.Message)
			return
		}
		a.internal(w, err)
		return
	}
	warnings := res.Warnings
	if warnings == nil {
		warnings = []string{}
	}

	// Settings before the change, for the audit log (a new page starts private).
	before, err := a.capture(ctx, base)
	if err != nil {
		a.internal(w, err)
		return
	}

	// Idempotency: same manifest as the current version and no meta change.
	if exists {
		cur, err := a.deps.DB.GetVersion(ctx, page.ID, page.CurrentVersion)
		if err != nil && !errors.Is(err, db.ErrNotFound) {
			a.internal(w, err)
			return
		}
		same := err == nil && cur.ManifestHash == res.ManifestHash
		changed := shareChanged || settingsChanged || (meta.Title != nil && *meta.Title != page.Title)
		if meta.Expire != nil && (!never || page.ExpiresAt != nil || !page.IdleExempt) {
			changed = true
		}
		if meta.Tags != nil {
			old, err := a.deps.DB.ListPageTags(ctx, page.ID)
			if err != nil {
				a.internal(w, err)
				return
			}
			if !sameStrings(old, tags) {
				changed = true
			}
		}
		if same {
			// Meta-only change (or none): update the page, no new version.
			if changed {
				if meta.Title != nil {
					patch.Title = meta.Title
				}
				patch.UpdatedByToken = tokenID(r)
				if err := a.deps.DB.UpdatePage(ctx, page.ID, patch); err != nil {
					a.internal(w, err)
					return
				}
				if meta.Tags != nil {
					if err := a.deps.DB.SetPageTags(ctx, page.ID, tags); err != nil {
						a.internal(w, err)
						return
					}
				}
				a.auditChange(r, "page.publish", before, page.ID, nil)
			}
			a.writePublish(w, r, http.StatusOK, page.ID, false, warnings)
			return
		}
	}

	// Record blobs, version, files and tags in one transaction.
	files := make([]db.VersionFile, len(res.Files))
	for i, rf := range res.Files {
		files[i] = db.VersionFile{Path: rf.Path, BlobSHA256: rf.SHA256, Size: rf.Size, ContentType: rf.ContentType, Role: rf.Role}
	}
	pp := db.PublishParams{
		Slug: slug, TokenID: tokenID(r), Files: files,
		Version: db.Version{
			ManifestHash: res.ManifestHash, Kind: res.Kind, Entry: res.Entry, Title: res.Title,
			SizeBytes: res.TotalSize, FileCount: int64(len(files)), TokenID: tokenID(r),
		},
	}
	if exists {
		pp.PageID = page.ID
		if meta.Title != nil {
			pp.SetTitle, pp.PageTitle = true, *meta.Title
		}
	} else {
		pp.PageTitle = res.Title
		if meta.Title != nil {
			pp.PageTitle = *meta.Title
		}
	}
	if meta.Tags != nil {
		pp.Tags = &tags
	} else if !exists && len(res.Tags) > 0 {
		var ok []string
		for _, t := range res.Tags {
			if tagRe.MatchString(t) {
				ok = append(ok, t)
			}
		}
		ok, _ = normTags(ok)
		pp.Tags = &ok
	}
	pageID, newVer, err := a.deps.DB.PublishVersion(ctx, pp)
	// A concurrent create may have taken the random ID: retry with a new one.
	for i := 0; i < 5 && meta.ID == "" && errors.Is(err, db.ErrSlugTaken); i++ {
		s, rerr := randomSlug()
		if rerr != nil {
			a.internal(w, rerr)
			return
		}
		pp.Slug = s
		pageID, newVer, err = a.deps.DB.PublishVersion(ctx, pp)
	}
	if errors.Is(err, db.ErrSlugTaken) {
		auth.WriteError(w, http.StatusConflict, "conflict", "slug was taken concurrently")
		return
	}
	if err != nil {
		a.internal(w, err)
		return
	}
	if shareChanged || settingsChanged || patch.ClearExpiresAt || patch.ExpiresAt != nil {
		patch.UpdatedByToken = tokenID(r)
		if err := a.deps.DB.UpdatePage(ctx, pageID, patch); err != nil {
			a.internal(w, err)
			return
		}
	}
	action, ver := "page.create", any(newVer.Number)
	if exists {
		action, ver = "page.publish", map[string]any{"old": page.CurrentVersion, "new": newVer.Number}
	}
	a.auditChange(r, action, before, pageID, map[string]any{"version": ver})
	a.deps.Broker.Emit(pageID, newVer.Number)
	a.writePublish(w, r, http.StatusCreated, pageID, true, warnings)
}

func (a *API) writePublish(w http.ResponseWriter, r *http.Request, status int, id int64, created bool, warnings []string) {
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
	out, err := a.buildPage(r.Context(), p, labels, false)
	if err != nil {
		a.internal(w, err)
		return
	}
	writeJSON(w, status, publishOut{pageOut: out, Created: created, Warnings: warnings})
}
