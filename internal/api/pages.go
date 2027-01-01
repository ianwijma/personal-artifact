package api

import (
	"archive/tar"
	"compress/gzip"
	"errors"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/ianwijma/personal-artifact/internal/auth"
	"github.com/ianwijma/personal-artifact/internal/blob"
	"github.com/ianwijma/personal-artifact/internal/db"
	"github.com/ianwijma/personal-artifact/internal/stats"
)

func (a *API) listPages(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := db.PageQuery{Tag: q.Get("tag"), Query: q.Get("q"), Account: q.Get("account")}
	switch q.Get("state") {
	case "", "active":
	case "trash":
		f.Trashed = true
	default:
		invalid("invalid_state", "state must be active or trash").write(w)
		return
	}
	switch s := q.Get("sort"); s {
	case "", "updated", "created", "views", "views30", "viewed", "size", "disk", "title", "expires":
		f.Sort = s
		f.ViewsFrom = stats.Day(a.deps.Now().AddDate(0, 0, -29)) // like views_30d
	default:
		invalid("invalid_sort", "sort must be updated, created, views, views30, viewed, size, disk, title or expires").write(w)
		return
	}
	limit := 50
	if s := q.Get("limit"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n < 1 {
			invalid("invalid_limit", "limit must be a positive integer").write(w)
			return
		}
		limit = min(n, 200)
	}
	if s := q.Get("cursor"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n < 0 {
			invalid("invalid_cursor", "bad cursor").write(w)
			return
		}
		f.Offset = n
	}
	f.Limit = limit + 1
	pages, err := a.deps.DB.ListPagesQuery(r.Context(), f)
	if err != nil {
		a.internal(w, err)
		return
	}
	var next *string
	if len(pages) > limit {
		pages = pages[:limit]
		s := strconv.Itoa(f.Offset + limit)
		next = &s
	}
	labels, err := a.tokenLabels(r.Context())
	if err != nil {
		a.internal(w, err)
		return
	}
	out := make([]pageOut, 0, len(pages))
	for _, p := range pages {
		po, err := a.buildPage(r.Context(), p, labels, false)
		if err != nil {
			a.internal(w, err)
			return
		}
		out = append(out, po)
	}
	writeJSON(w, http.StatusOK, map[string]any{"pages": out, "next_cursor": next})
}

func (a *API) getPage(w http.ResponseWriter, r *http.Request) {
	p, ok := a.loadPage(w, r)
	if !ok {
		return
	}
	a.respondPage(w, r, http.StatusOK, p.ID)
}

// pageStats handles GET /pages/{slug}/stats?days=N.
func (a *API) pageStats(w http.ResponseWriter, r *http.Request) {
	p, ok := a.loadPage(w, r)
	if !ok {
		return
	}
	days := 30
	if s := r.URL.Query().Get("days"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n < 1 || n > 365 {
			invalid("invalid_days", "days must be 1-365").write(w)
			return
		}
		days = n
	}
	ctx, now := r.Context(), a.deps.Now()
	since := func(n int) (int64, error) {
		return a.deps.DB.ViewsSince(ctx, p.ID, stats.Day(now.AddDate(0, 0, -(n-1))))
	}
	v7, err := since(7)
	if err != nil {
		a.internal(w, err)
		return
	}
	v30, err := since(30)
	if err != nil {
		a.internal(w, err)
		return
	}
	rows, err := a.deps.DB.ViewDays(ctx, p.ID, stats.Day(now.AddDate(0, 0, -(days-1))))
	if err != nil {
		a.internal(w, err)
		return
	}
	type dayOut struct {
		Day     string `json:"day"`
		Views   int64  `json:"views"`
		Uniques int64  `json:"uniques"`
	}
	out := make([]dayOut, 0, len(rows))
	for _, d := range rows {
		out = append(out, dayOut{d.Day, d.Views, d.Uniques})
	}
	writeJSON(w, http.StatusOK, map[string]any{"total": p.ViewsTotal, "views_7d": v7, "views_30d": v30, "days": out})
}

func (a *API) listVersions(w http.ResponseWriter, r *http.Request) {
	p, ok := a.loadPage(w, r)
	if !ok {
		return
	}
	vs, err := a.deps.DB.ListVersions(r.Context(), p.ID)
	if err != nil {
		a.internal(w, err)
		return
	}
	labels, err := a.tokenLabels(r.Context())
	if err != nil {
		a.internal(w, err)
		return
	}
	out := make([]versionOut, 0, len(vs))
	for _, v := range vs {
		out = append(out, a.versionOut(v, labels, p.CurrentVersion))
	}
	writeJSON(w, http.StatusOK, map[string]any{"versions": out})
}

func (a *API) versionOut(v db.Version, labels map[int64]string, current int64) versionOut {
	return versionOut{
		Number: v.Number, Kind: v.Kind, Entry: v.Entry, Title: v.Title, SizeBytes: v.SizeBytes,
		FileCount: v.FileCount, ManifestHash: v.ManifestHash, Account: account(labels, v.TokenID),
		Current: v.Number == current, CreatedAt: tsv(v.CreatedAt),
	}
}

// archive streams a tar.gz of a version's source files.
func (a *API) archive(w http.ResponseWriter, r *http.Request) {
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
	w.Header().Set("Content-Type", "application/gzip")
	w.Header().Set("Content-Disposition", `attachment; filename="`+p.Slug+"-v"+strconv.FormatInt(v.Number, 10)+`.tar.gz"`)
	gz := gzip.NewWriter(w)
	tw := tar.NewWriter(gz)
	for _, f := range files {
		if f.Role != "source" {
			continue
		}
		if err := a.tarFile(r, tw, f, time.Unix(v.CreatedAt, 0)); err != nil {
			// Headers are sent; abort the stream so the client sees a broken archive.
			a.deps.Logger.Error("archive", "err", err, "slug", p.Slug)
			return
		}
	}
	if err := tw.Close(); err != nil {
		return
	}
	_ = gz.Close()
}

func (a *API) tarFile(r *http.Request, tw *tar.Writer, f db.VersionFile, mod time.Time) error {
	rc, _, err := a.deps.Blob.Open(r.Context(), blob.BlobKey(f.BlobSHA256))
	if err != nil {
		return err
	}
	defer rc.Close()
	if err := tw.WriteHeader(&tar.Header{Name: f.Path, Mode: 0o644, Size: f.Size, ModTime: mod, Typeflag: tar.TypeReg}); err != nil {
		return err
	}
	_, err = io.Copy(tw, rc)
	return err
}
