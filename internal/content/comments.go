package content

import (
	"encoding/json"
	"net/http"

	"github.com/ianwijma/personal-artifact/internal/auth"
	"github.com/ianwijma/personal-artifact/internal/comments"
	"github.com/ianwijma/personal-artifact/internal/runtime"
)

// viewerComments handles GET and POST /_pa/comments/<id> (spec section 18):
// the page token authenticates; the page setting viewer_comments (D19) must be
// on, else 403. Viewers see all comments (D26) and can add and reply, nothing else.
func (s *Server) viewerComments(w http.ResponseWriter, r *http.Request) {
	if runtime.Preflight(w, r) {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		w.Header().Set("Allow", "GET, POST, OPTIONS")
		auth.WriteError(w, http.StatusMethodNotAllowed, "invalid_method", "GET or POST only")
		return
	}
	claims, p, err := s.signer.Verify(r.Context(), s.deps.DB, runtime.FromRequest(r, false), s.deps.Now())
	if err != nil || p.Slug != r.PathValue("id") {
		auth.WriteError(w, http.StatusUnauthorized, "unauthorized", "invalid page token")
		return
	}
	if !p.ViewerComments {
		auth.WriteError(w, http.StatusForbidden, "forbidden", "comments are off for this page")
		return
	}
	ctx := r.Context()
	if r.Method == http.MethodGet {
		all, err := s.deps.DB.ListComments(ctx, p.ID)
		if err != nil {
			s.deps.Logger.Error("viewer comments list", "err", err)
			auth.WriteError(w, http.StatusInternalServerError, "internal", "internal error")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"comments": comments.ToOuts(all)})
		return
	}

	key := auth.ClientIP(r, s.deps.Config.TrustedProxies) + "|" + p.Slug
	if s.commentLimiter.Blocked(key) {
		auth.WriteError(w, http.StatusTooManyRequests, "rate_limited", "too many comments, try again later")
		return
	}
	var body struct {
		Name     string          `json:"name"`
		Body     string          `json:"body"`
		ParentID *int64          `json:"parent_id"`
		Anchor   json.RawMessage `json:"anchor"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&body); err != nil {
		auth.WriteError(w, http.StatusUnprocessableEntity, "invalid_body", "body must be valid JSON")
		return
	}
	name, e := comments.ValidateName(body.Name)
	if e != nil {
		auth.WriteError(w, http.StatusUnprocessableEntity, e.Code, e.Msg)
		return
	}
	in := comments.Input{Body: body.Body, ParentID: body.ParentID, Anchor: body.Anchor,
		AuthorKind: comments.KindViewer, AuthorLabel: name}
	if body.ParentID == nil {
		in.Version = &claims.Version // the version the viewer was looking at
	}
	c, e, err := comments.Create(ctx, s.deps.DB, p, in)
	if e != nil {
		auth.WriteError(w, http.StatusUnprocessableEntity, e.Code, e.Msg)
		return
	}
	if err != nil {
		s.deps.Logger.Error("viewer comments create", "err", err)
		auth.WriteError(w, http.StatusInternalServerError, "internal", "internal error")
		return
	}
	s.commentLimiter.Fail(key) // one post counted
	writeJSON(w, http.StatusCreated, comments.ToOut(c))
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
