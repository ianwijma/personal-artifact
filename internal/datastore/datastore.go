// Package datastore is the per-page key-value store (spec section 20): the
// rules shared by the page endpoints (/_pa/data) and the owner API, plus the
// page-token HTTP handler.
package datastore

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"time"

	"github.com/ianwijma/personal-artifact/internal/auth"
	"github.com/ianwijma/personal-artifact/internal/db"
	"github.com/ianwijma/personal-artifact/internal/runtime"
)

// KeyRe is the allowed key shape.
var KeyRe = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,128}$`)

// Limits are PA_DATA_MAX_VALUE_KB and PA_DATA_MAX_KB_PER_PAGE in bytes.
type Limits struct {
	MaxValueBytes int
	MaxPageBytes  int
}

// Error is a rule failure with its HTTP status and API code.
type Error struct {
	Status int
	Code   string
	Msg    string
}

// Item is the JSON shape of one key.
type Item struct {
	Key       string          `json:"key"`
	Value     json.RawMessage `json:"value"`
	UpdatedAt string          `json:"updated_at"`
}

// ToItem converts a row.
func ToItem(it db.DataItem) Item {
	return Item{Key: it.Key, Value: json.RawMessage(it.Value), UpdatedAt: time.Unix(it.UpdatedAt, 0).UTC().Format(time.RFC3339)}
}

// ToItems converts rows (never nil, so JSON shows []).
func ToItems(l []db.DataItem) []Item {
	out := make([]Item, 0, len(l))
	for _, it := range l {
		out = append(out, ToItem(it))
	}
	return out
}

// ETag is the entity tag of a row: its revision counter (opaque to clients).
func ETag(it db.DataItem) string { return `"` + strconv.FormatInt(it.Rev, 10) + `"` }

// ParseIfMatch reads an If-Match header (nil = absent or `*`).
func ParseIfMatch(h string) (*int64, bool) {
	if h == "" || h == "*" {
		return nil, true
	}
	if len(h) >= 2 && h[0] == '"' && h[len(h)-1] == '"' {
		h = h[1 : len(h)-1]
	}
	n, err := strconv.ParseInt(h, 10, 64)
	if err != nil {
		return nil, false
	}
	return &n, true
}

// Put validates and stores one value. A rule failure comes back as *Error.
func Put(ctx context.Context, d *db.DB, pageID int64, key string, raw []byte, ifMatch *int64, l Limits) (db.DataItem, *Error, error) {
	if !KeyRe.MatchString(key) {
		return db.DataItem{}, &Error{http.StatusUnprocessableEntity, "invalid_key", "key must match [A-Za-z0-9._:-]{1,128}"}, nil
	}
	if len(raw) > l.MaxValueBytes {
		return db.DataItem{}, &Error{http.StatusRequestEntityTooLarge, "quota_exceeded", "value is larger than the per-value limit"}, nil
	}
	if !json.Valid(raw) {
		return db.DataItem{}, &Error{http.StatusUnprocessableEntity, "invalid_body", "body must be one JSON value"}, nil
	}
	it, err := d.PutData(ctx, pageID, key, string(raw), ifMatch, l.MaxPageBytes)
	switch {
	case errors.Is(err, db.ErrQuota):
		return db.DataItem{}, &Error{http.StatusRequestEntityTooLarge, "quota_exceeded", "page data quota exceeded"}, nil
	case errors.Is(err, db.ErrPrecondition):
		return db.DataItem{}, &Error{http.StatusPreconditionFailed, "precondition_failed", "If-Match does not match"}, nil
	case err != nil:
		return db.DataItem{}, nil, err
	}
	return it, nil, nil
}

// --- /_pa/data ---

// Server answers /_pa/data/<id>[/<key>].
type Server struct {
	DB     *db.DB
	Limits Limits
	// Verify checks the page token of the request against the page id in the
	// path; ok=false means 401 was already due.
	Verify  func(r *http.Request) (runtime.Claims, db.Page, bool)
	Limiter *auth.Limiter // writes per IP per page
	Client  func(r *http.Request) string
	Logger  interface {
		Error(msg string, args ...any)
	}
}

func fail(w http.ResponseWriter, status int, code, msg string) { auth.WriteError(w, status, code, msg) }

// Handle serves both routes; it expects PathValue "id" and optional "key".
func (s *Server) Handle(w http.ResponseWriter, r *http.Request) {
	if runtime.Preflight(w, r) {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	_, p, ok := s.Verify(r)
	if !ok {
		fail(w, http.StatusUnauthorized, "unauthorized", "invalid page token")
		return
	}
	if !p.Allows(db.PermData) {
		fail(w, http.StatusForbidden, "not_enabled", "the data store is off for this page (owner: pa allow "+p.Slug+" data)")
		return
	}
	key := r.PathValue("key")
	if key == "" {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET, OPTIONS")
			fail(w, http.StatusMethodNotAllowed, "invalid_method", "GET only")
			return
		}
		s.list(w, r, p)
		return
	}
	switch r.Method {
	case http.MethodGet:
		s.get(w, r, p, key)
	case http.MethodPut, http.MethodDelete:
		s.write(w, r, p, key)
	default:
		w.Header().Set("Allow", "GET, PUT, DELETE, OPTIONS")
		fail(w, http.StatusMethodNotAllowed, "invalid_method", "GET, PUT or DELETE only")
	}
}

func (s *Server) internal(w http.ResponseWriter, err error) {
	if s.Logger != nil {
		s.Logger.Error("data store", "err", err)
	}
	fail(w, http.StatusInternalServerError, "internal", "internal error")
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (s *Server) list(w http.ResponseWriter, r *http.Request, p db.Page) {
	items, err := s.DB.ListData(r.Context(), p.ID, r.URL.Query().Get("prefix"))
	if err != nil {
		s.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": ToItems(items)})
}

func (s *Server) get(w http.ResponseWriter, r *http.Request, p db.Page, key string) {
	it, err := s.DB.GetData(r.Context(), p.ID, key)
	if errors.Is(err, db.ErrNotFound) {
		if r.URL.Query().Get("optional") == "1" { // runtime get: no console 404
			w.WriteHeader(http.StatusNoContent)
			return
		}
		fail(w, http.StatusNotFound, "not_found", "no such key")
		return
	}
	if err != nil {
		s.internal(w, err)
		return
	}
	w.Header().Set("ETag", ETag(it))
	writeJSON(w, http.StatusOK, ToItem(it))
}

func (s *Server) write(w http.ResponseWriter, r *http.Request, p db.Page, key string) {
	limKey := s.Client(r) + "|" + p.Slug
	if s.Limiter.Blocked(limKey) {
		fail(w, http.StatusTooManyRequests, "rate_limited", "too many writes, try again later")
		return
	}
	ifMatch, ok := ParseIfMatch(r.Header.Get("If-Match"))
	if !ok {
		fail(w, http.StatusUnprocessableEntity, "invalid_if_match", "If-Match must be an ETag from this store")
		return
	}
	s.Limiter.Fail(limKey) // one write counted
	if r.Method == http.MethodDelete {
		err := s.DB.DeleteData(r.Context(), p.ID, key, ifMatch)
		switch {
		case errors.Is(err, db.ErrNotFound):
			fail(w, http.StatusNotFound, "not_found", "no such key")
		case errors.Is(err, db.ErrPrecondition):
			fail(w, http.StatusPreconditionFailed, "precondition_failed", "If-Match does not match")
		case err != nil:
			s.internal(w, err)
		default:
			w.WriteHeader(http.StatusNoContent)
		}
		return
	}
	// One byte over the limit is enough to know it is too large.
	raw, err := io.ReadAll(io.LimitReader(r.Body, int64(s.Limits.MaxValueBytes)+1))
	if err != nil {
		fail(w, http.StatusUnprocessableEntity, "invalid_body", "cannot read body")
		return
	}
	it, e, err := Put(r.Context(), s.DB, p.ID, key, raw, ifMatch, s.Limits)
	if e != nil {
		fail(w, e.Status, e.Code, e.Msg)
		return
	}
	if err != nil {
		s.internal(w, err)
		return
	}
	w.Header().Set("ETag", ETag(it))
	writeJSON(w, http.StatusOK, ToItem(it))
}
