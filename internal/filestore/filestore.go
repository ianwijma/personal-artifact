// Package filestore is the per-page file storage (spec section 26, D45, D46):
// a page stores binary files at run time (a recording, an upload); only the
// owner reads them back (API, CLI, file explorer). It holds the rules shared by
// the page endpoint (/_pa/files) and the owner API, plus the page-token handler.
package filestore

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/ianwijma/personal-artifact/internal/auth"
	"github.com/ianwijma/personal-artifact/internal/blob"
	"github.com/ianwijma/personal-artifact/internal/config"
	"github.com/ianwijma/personal-artifact/internal/db"
	"github.com/ianwijma/personal-artifact/internal/runtime"
)

// NameRe is the allowed file name: flat (no folders), no leading dot.
var NameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

// MaxLimitMB is the highest per-page limit that can be set.
const MaxLimitMB = 102400

// Limits are the file storage limits of one page, in bytes.
type Limits struct {
	MaxFileBytes int64
	MaxPageBytes int64
}

// LimitsMB returns the limits of a page in MB: its own, else the server default.
func LimitsMB(c config.Config, p db.Page) (fileMB, pageMB int64) {
	fileMB, pageMB = int64(c.FilesMaxFileMB), int64(c.FilesMaxMBPage)
	if p.FilesMaxFileMB != nil {
		fileMB = *p.FilesMaxFileMB
	}
	if p.FilesMaxPageMB != nil {
		pageMB = *p.FilesMaxPageMB
	}
	return fileMB, pageMB
}

// LimitsFor returns the limits of a page in bytes.
func LimitsFor(c config.Config, p db.Page) Limits {
	f, pg := LimitsMB(c, p)
	return Limits{MaxFileBytes: f << 20, MaxPageBytes: pg << 20}
}

// Error is a rule failure with its HTTP status and API code.
type Error struct {
	Status int
	Code   string
	Msg    string
}

// Item is the JSON shape of one stored file.
type Item struct {
	Name        string `json:"name"`
	Size        int64  `json:"size"`
	ContentType string `json:"content_type"`
	CreatedAt   string `json:"created_at"`
	UpdatedAt   string `json:"updated_at"`
}

func ts(v int64) string { return time.Unix(v, 0).UTC().Format(time.RFC3339) }

// ToItem converts a row.
func ToItem(f db.PageFile) Item {
	return Item{Name: f.Name, Size: f.Size, ContentType: f.ContentType, CreatedAt: ts(f.CreatedAt), UpdatedAt: ts(f.UpdatedAt)}
}

// ToItems converts rows (never nil, so JSON shows []).
func ToItems(l []db.PageFile) []Item {
	out := make([]Item, 0, len(l))
	for _, f := range l {
		out = append(out, ToItem(f))
	}
	return out
}

// CleanType returns a safe stored content type: a parsable media type, else
// application/octet-stream.
func CleanType(h string) string {
	mt, params, err := mime.ParseMediaType(h)
	if err != nil || !strings.Contains(mt, "/") {
		return "application/octet-stream"
	}
	if out := mime.FormatMediaType(mt, params); out != "" && len(out) <= 200 {
		return out
	}
	return mt
}

// Store writes and reads stored files.
type Store struct {
	Config config.Config
	DB     *db.DB
	Blob   blob.Store
	// BlobMu is shared with the sweeper: a write holds RLock from before the
	// blob write until its row is committed; blob GC holds Lock.
	BlobMu *sync.RWMutex
}

// Put validates and stores one file of a page; an existing name is replaced.
// A rule failure comes back as *Error.
func (s *Store) Put(ctx context.Context, p db.Page, name, contentType string, body io.Reader) (db.PageFile, *Error, error) {
	if !NameRe.MatchString(name) {
		return db.PageFile{}, &Error{http.StatusUnprocessableEntity, "invalid_name", "file name must match [A-Za-z0-9][A-Za-z0-9._-]{0,127}"}, nil
	}
	l := LimitsFor(s.Config, p)
	// Spool to a temp file while hashing: the blob key is the content hash.
	tmp, err := os.CreateTemp("", "pa-file-*")
	if err != nil {
		return db.PageFile{}, nil, err
	}
	defer func() {
		tmp.Close()
		os.Remove(tmp.Name())
	}()
	h := sha256.New()
	// One byte over the limit is enough to know it is too large.
	n, err := io.Copy(io.MultiWriter(tmp, h), io.LimitReader(body, l.MaxFileBytes+1))
	if err != nil {
		return db.PageFile{}, &Error{http.StatusUnprocessableEntity, "invalid_body", "cannot read body"}, nil
	}
	if n > l.MaxFileBytes {
		return db.PageFile{}, &Error{http.StatusRequestEntityTooLarge, "quota_exceeded",
			fmt.Sprintf("file is larger than the per-file limit (%d MB)", l.MaxFileBytes>>20)}, nil
	}
	if n == 0 {
		return db.PageFile{}, &Error{http.StatusUnprocessableEntity, "invalid_body", "file is empty"}, nil
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		return db.PageFile{}, nil, err
	}
	f := db.PageFile{Name: name, BlobSHA256: hex.EncodeToString(h.Sum(nil)), Size: n, ContentType: CleanType(contentType)}
	full := &Error{http.StatusRequestEntityTooLarge, "quota_exceeded",
		fmt.Sprintf("page file storage is full (limit %d MB)", l.MaxPageBytes>>20)}
	// Early check, so a full page costs no blob write; PutPageFile checks again in its transaction.
	_, used, err := s.DB.PageFilesUsage(ctx, p.ID)
	if err != nil {
		return db.PageFile{}, nil, err
	}
	if old, err := s.DB.GetPageFile(ctx, p.ID, name); err == nil {
		used -= old.Size
	}
	if used+n > l.MaxPageBytes {
		return db.PageFile{}, full, nil
	}
	if s.BlobMu != nil {
		s.BlobMu.RLock()
		defer s.BlobMu.RUnlock()
	}
	if err := s.Blob.Put(ctx, blob.BlobKey(f.BlobSHA256), tmp, n, f.ContentType); err != nil {
		return db.PageFile{}, nil, err
	}
	out, err := s.DB.PutPageFile(ctx, p.ID, f, l.MaxPageBytes)
	if errors.Is(err, db.ErrQuota) {
		return db.PageFile{}, full, nil
	}
	if err != nil {
		return db.PageFile{}, nil, err
	}
	return out, nil, nil
}

// Open returns the bytes of a stored file.
func (s *Store) Open(ctx context.Context, f db.PageFile) (io.ReadSeekCloser, error) {
	rc, _, err := s.Blob.Open(ctx, blob.BlobKey(f.BlobSHA256))
	return rc, err
}

// --- /_pa/files ---

// Server answers PUT /_pa/files/<id>/<name>: the page stores a file. A page
// can only write; reading back is the owner's (D45).
type Server struct {
	Store *Store
	// Verify checks the page token of the request against the page id in the
	// path; ok=false means 401 is due.
	Verify  func(r *http.Request) (runtime.Claims, db.Page, bool)
	Limiter *auth.Limiter // writes per IP per page
	Client  func(r *http.Request) string
	Logger  interface {
		Error(msg string, args ...any)
	}
}

// Handle expects PathValue "id" and "name".
func (s *Server) Handle(w http.ResponseWriter, r *http.Request) {
	if runtime.Preflight(w, r) {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	_, p, ok := s.Verify(r)
	if !ok {
		auth.WriteError(w, http.StatusUnauthorized, "unauthorized", "invalid page token")
		return
	}
	if r.Method != http.MethodPut {
		w.Header().Set("Allow", "PUT, OPTIONS")
		auth.WriteError(w, http.StatusMethodNotAllowed, "invalid_method", "PUT only: a page can store files, only the owner reads them")
		return
	}
	if !p.Allows(db.PermFiles) {
		auth.WriteError(w, http.StatusForbidden, "not_enabled", "file storage is off for this page (owner: pa allow "+p.Slug+" files)")
		return
	}
	limKey := s.Client(r) + "|" + p.Slug
	if s.Limiter.Blocked(limKey) {
		auth.WriteError(w, http.StatusTooManyRequests, "rate_limited", "too many writes, try again later")
		return
	}
	s.Limiter.Fail(limKey) // one write counted
	f, e, err := s.Store.Put(r.Context(), p, r.PathValue("name"), r.Header.Get("Content-Type"), r.Body)
	if e != nil {
		auth.WriteError(w, e.Status, e.Code, e.Msg)
		return
	}
	if err != nil {
		if s.Logger != nil {
			s.Logger.Error("file store", "err", err)
		}
		auth.WriteError(w, http.StatusInternalServerError, "internal", "internal error")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(ToItem(f))
}
