// Package comments holds the rules shared by the owner API and the viewer
// endpoint: body and anchor checks, one-level threads, output shape (spec
// section 18). Re-anchoring on later versions happens in the browser.
package comments

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/ianwijma/personal-artifact/internal/db"
)

// Limits.
const (
	MaxBodyBytes  = 10 << 10
	MaxExactRunes = 2000
	MaxCtxRunes   = 32 // prefix and suffix
	MaxNameRunes  = 40
)

// Author kinds and states.
const (
	KindOwner  = "owner"
	KindAgent  = "agent"
	KindViewer = "viewer"

	StateOpen     = "open"
	StateResolved = "resolved"
)

// Error is a rule failure. Code is the API error code; "not_found" maps to
// 404, anything else to 422.
type Error struct{ Code, Msg string }

func (e *Error) Error() string { return e.Msg }

func invalid(code, msg string) *Error { return &Error{code, msg} }

// ValidateBody trims and checks a comment body.
func ValidateBody(s string) (string, *Error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", invalid("invalid_body", "body is required")
	}
	if len(s) > MaxBodyBytes {
		return "", invalid("invalid_body", "body is larger than 10 KB")
	}
	if !utf8.ValidString(s) {
		return "", invalid("invalid_body", "body must be UTF-8")
	}
	return s, nil
}

// ValidateName trims and checks a viewer display name (max 40 characters).
func ValidateName(s string) (string, *Error) {
	s = strings.TrimSpace(s)
	if s == "" || utf8.RuneCountInString(s) > MaxNameRunes || !utf8.ValidString(s) {
		return "", invalid("invalid_name", "name must be 1-40 characters")
	}
	return s, nil
}

// Anchor is the W3C-style text quote selector stored with a comment.
type Anchor struct {
	Path  string `json:"path"`
	Quote struct {
		Exact  string `json:"exact"`
		Prefix string `json:"prefix"`
		Suffix string `json:"suffix"`
	} `json:"quote"`
	Position *struct {
		Start int `json:"start"`
		End   int `json:"end"`
	} `json:"position,omitempty"`
}

// NormalizeAnchor checks an anchor and returns the JSON to store ("" for none).
func NormalizeAnchor(raw json.RawMessage) (string, *Error) {
	if len(raw) == 0 || string(raw) == "null" {
		return "", nil
	}
	var a Anchor
	if err := json.Unmarshal(raw, &a); err != nil {
		return "", invalid("invalid_anchor", "anchor must be an object with path and quote")
	}
	switch {
	case a.Path == "" || len(a.Path) > 255:
		return "", invalid("invalid_anchor", "anchor.path is required (max 255 bytes)")
	case a.Quote.Exact == "" || utf8.RuneCountInString(a.Quote.Exact) > MaxExactRunes:
		return "", invalid("invalid_anchor", "anchor.quote.exact must be 1-2000 characters")
	case utf8.RuneCountInString(a.Quote.Prefix) > MaxCtxRunes || utf8.RuneCountInString(a.Quote.Suffix) > MaxCtxRunes:
		return "", invalid("invalid_anchor", "anchor prefix and suffix are at most 32 characters")
	}
	b, _ := json.Marshal(a)
	return string(b), nil
}

// Input is a new comment.
type Input struct {
	Body        string
	ParentID    *int64
	Anchor      json.RawMessage
	Version     *int64 // nil = current version (or the parent's)
	AuthorKind  string
	AuthorLabel string
}

// Create validates and stores a comment on page p. A reply points at a root
// comment of the same page, takes its version and carries no anchor.
func Create(ctx context.Context, d *db.DB, p db.Page, in Input) (db.Comment, *Error, error) {
	body, e := ValidateBody(in.Body)
	if e != nil {
		return db.Comment{}, e, nil
	}
	anchor, e := NormalizeAnchor(in.Anchor)
	if e != nil {
		return db.Comment{}, e, nil
	}
	c := db.Comment{PageID: p.ID, AuthorKind: in.AuthorKind, AuthorLabel: in.AuthorLabel, Body: body, Anchor: anchor}
	if in.ParentID != nil {
		parent, err := d.GetComment(ctx, *in.ParentID)
		if errors.Is(err, db.ErrNotFound) || (err == nil && parent.PageID != p.ID) {
			return db.Comment{}, invalid("invalid_parent", "parent comment not found on this page"), nil
		}
		if err != nil {
			return db.Comment{}, nil, err
		}
		if parent.ParentID != nil {
			return db.Comment{}, invalid("invalid_parent", "replies go to a root comment (one level only)"), nil
		}
		if anchor != "" {
			return db.Comment{}, invalid("invalid_anchor", "a reply has no anchor"), nil
		}
		c.ParentID, c.VersionNumber = in.ParentID, parent.VersionNumber
	} else {
		c.VersionNumber = p.CurrentVersion
		if in.Version != nil {
			if _, err := d.GetVersion(ctx, p.ID, *in.Version); errors.Is(err, db.ErrNotFound) {
				return db.Comment{}, invalid("invalid_version", "no such version"), nil
			} else if err != nil {
				return db.Comment{}, nil, err
			}
			c.VersionNumber = *in.Version
		}
	}
	out, err := d.CreateComment(ctx, c)
	return out, nil, err
}

// Filter applies the list query. state is open, resolved or all (a reply
// follows its root); since keeps rows updated at or after it (0 = off);
// version keeps one version's comments (0 = all).
func Filter(all []db.Comment, state string, since, version int64) []db.Comment {
	rootState := map[int64]string{}
	for _, c := range all {
		if c.ParentID == nil {
			rootState[c.ID] = c.State
		}
	}
	var out []db.Comment
	for _, c := range all {
		st := c.State
		if c.ParentID != nil {
			st = rootState[*c.ParentID]
		}
		switch {
		case state != "all" && st != state,
			since > 0 && c.UpdatedAt < since,
			version > 0 && c.VersionNumber != version:
			continue
		}
		out = append(out, c)
	}
	return out
}

// Out is the JSON shape of a comment.
type Out struct {
	ID          int64           `json:"id"`
	ParentID    *int64          `json:"parent_id"`
	Version     int64           `json:"version"`
	AuthorKind  string          `json:"author_kind"`
	AuthorLabel string          `json:"author_label"`
	Body        string          `json:"body"`
	Anchor      json.RawMessage `json:"anchor"`
	Path        string          `json:"path"`
	Quote       string          `json:"quote"`
	State       string          `json:"state"`
	CreatedAt   string          `json:"created_at"`
	UpdatedAt   string          `json:"updated_at"`
}

func rfc3339(v int64) string { return time.Unix(v, 0).UTC().Format(time.RFC3339) }

// ToOut converts a row to its JSON shape.
func ToOut(c db.Comment) Out {
	o := Out{
		ID: c.ID, ParentID: c.ParentID, Version: c.VersionNumber, AuthorKind: c.AuthorKind,
		AuthorLabel: c.AuthorLabel, Body: c.Body, Anchor: json.RawMessage("null"), State: c.State,
		CreatedAt: rfc3339(c.CreatedAt), UpdatedAt: rfc3339(c.UpdatedAt),
	}
	if c.Anchor != "" {
		o.Anchor = json.RawMessage(c.Anchor)
		var a Anchor
		if json.Unmarshal([]byte(c.Anchor), &a) == nil {
			o.Path, o.Quote = a.Path, a.Quote.Exact
		}
	}
	return o
}

// ToOuts converts a list (never nil).
func ToOuts(in []db.Comment) []Out {
	out := make([]Out, 0, len(in))
	for _, c := range in {
		out = append(out, ToOut(c))
	}
	return out
}
