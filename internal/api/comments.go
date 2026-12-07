package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/ianwijma/personal-artifact/internal/auth"
	"github.com/ianwijma/personal-artifact/internal/comments"
	"github.com/ianwijma/personal-artifact/internal/db"
)

func commentErr(w http.ResponseWriter, e *comments.Error) {
	status := http.StatusUnprocessableEntity
	if e.Code == "not_found" {
		status = http.StatusNotFound
	}
	(&apiErr{status, e.Code, e.Msg}).write(w)
}

// listComments handles GET /pages/{slug}/comments.
func (a *API) listComments(w http.ResponseWriter, r *http.Request) {
	p, ok := a.loadPage(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	state := q.Get("state")
	switch state {
	case "":
		state = "all"
	case "open", "resolved", "all":
	default:
		invalid("invalid_state", "state must be open, resolved or all").write(w)
		return
	}
	var since, version int64
	if s := q.Get("since"); s != "" {
		t, err := time.Parse(time.RFC3339, s)
		if err != nil {
			invalid("invalid_since", "since must be an RFC3339 time").write(w)
			return
		}
		since = t.Unix()
	}
	if s := q.Get("version"); s != "" {
		n, err := strconv.ParseInt(s, 10, 64)
		if err != nil || n < 1 {
			invalid("invalid_version", "version must be a positive number").write(w)
			return
		}
		version = n
	}
	all, err := a.deps.DB.ListComments(r.Context(), p.ID)
	if err != nil {
		a.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"comments": comments.ToOuts(comments.Filter(all, state, since, version))})
}

// createComment handles POST /pages/{slug}/comments.
func (a *API) createComment(w http.ResponseWriter, r *http.Request) {
	p, ok := a.loadPage(w, r)
	if !ok {
		return
	}
	var body struct {
		Body     string          `json:"body"`
		ParentID *int64          `json:"parent_id"`
		Anchor   json.RawMessage `json:"anchor"`
		Version  *int64          `json:"version"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	id, _ := auth.IdentityFrom(r.Context())
	in := comments.Input{Body: body.Body, ParentID: body.ParentID, Anchor: body.Anchor, Version: body.Version,
		AuthorKind: comments.KindOwner, AuthorLabel: "owner"}
	if !id.Owner {
		in.AuthorKind, in.AuthorLabel = comments.KindAgent, id.TokenLabel
	}
	c, e, err := comments.Create(r.Context(), a.deps.DB, p, in)
	if e != nil {
		commentErr(w, e)
		return
	}
	if err != nil {
		a.internal(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, comments.ToOut(c))
}

// loadComment finds the comment named in the path.
func (a *API) loadComment(w http.ResponseWriter, r *http.Request) (db.Comment, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err == nil {
		var c db.Comment
		if c, err = a.deps.DB.GetComment(r.Context(), id); err == nil {
			return c, true
		}
	}
	if err != nil && !errors.Is(err, db.ErrNotFound) {
		a.internal(w, err)
		return db.Comment{}, false
	}
	auth.WriteError(w, http.StatusNotFound, "not_found", "no such comment")
	return db.Comment{}, false
}

// getComment handles GET /comments/{id} (not in the spec table; the CLI needs
// it to find the page of a comment for `pa comments reply <id>`).
func (a *API) getComment(w http.ResponseWriter, r *http.Request) {
	c, ok := a.loadComment(w, r)
	if !ok {
		return
	}
	p, err := a.deps.DB.GetPageByID(r.Context(), c.PageID)
	if err != nil {
		a.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		comments.Out
		Slug string `json:"slug"`
	}{comments.ToOut(c), p.Slug})
}

// patchComment handles PATCH /comments/{id}: state (root comments) and body.
func (a *API) patchComment(w http.ResponseWriter, r *http.Request) {
	c, ok := a.loadComment(w, r)
	if !ok {
		return
	}
	var body struct {
		State *string `json:"state"`
		Body  *string `json:"body"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	if body.State == nil && body.Body == nil {
		invalid("invalid_body", "give state and/or body").write(w)
		return
	}
	if body.State != nil {
		if *body.State != comments.StateOpen && *body.State != comments.StateResolved {
			invalid("invalid_state", "state must be open or resolved").write(w)
			return
		}
		if c.ParentID != nil {
			invalid("invalid_state", "only a root comment can be resolved or reopened").write(w)
			return
		}
	}
	if body.Body != nil {
		s, e := comments.ValidateBody(*body.Body)
		if e != nil {
			commentErr(w, e)
			return
		}
		body.Body = &s
	}
	if err := a.deps.DB.UpdateComment(r.Context(), c.ID, body.State, body.Body); err != nil {
		a.internal(w, err)
		return
	}
	c, err := a.deps.DB.GetComment(r.Context(), c.ID)
	if err != nil {
		a.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, comments.ToOut(c))
}

// deleteComment handles DELETE /comments/{id} (replies go with a root).
func (a *API) deleteComment(w http.ResponseWriter, r *http.Request) {
	c, ok := a.loadComment(w, r)
	if !ok {
		return
	}
	if err := a.deps.DB.DeleteComment(r.Context(), c.ID); err != nil {
		a.internal(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
