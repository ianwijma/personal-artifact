package content

import (
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/ianwijma/personal-artifact/internal/runtime"
)

// heartbeat is the SSE keep-alive interval (spec section 16).
const heartbeat = 25 * time.Second

// live handles GET /_pa/live/<id>?t=<token>: a server-sent-events stream with
// one `version` event per publish or rollback of the page.
func (s *Server) live(w http.ResponseWriter, r *http.Request) {
	if runtime.Preflight(w, r) {
		return
	}
	if !s.deps.Config.LiveUpdate || s.deps.Broker == nil {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET, OPTIONS")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	token := runtime.FromRequest(r, true)
	_, p, err := s.signer.Verify(r.Context(), s.deps.DB, token, s.deps.Now())
	if err != nil || p.Slug != r.PathValue("id") {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	events, cancel, ok := s.deps.Broker.Subscribe(p.ID)
	if !ok {
		http.Error(w, "too many streams", http.StatusServiceUnavailable)
		return
	}
	defer cancel()

	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Accel-Buffering", "no")
	rc := http.NewResponseController(w)
	w.WriteHeader(http.StatusOK)
	_, _ = fmt.Fprint(w, ": ok\n\n")
	// Current version first, read after Subscribe so no publish is missed: a
	// client that was away (mobile tab frozen) learns about it on reconnect.
	if cur, err := s.deps.DB.GetPageByID(r.Context(), p.ID); err == nil && cur.CurrentVersion > 0 {
		_, _ = fmt.Fprintf(w, "event: version\ndata: %d\n\n", cur.CurrentVersion)
	}
	if rc.Flush() != nil {
		return
	}

	hb := s.heartbeat
	if hb <= 0 {
		hb = heartbeat
	}
	tick := time.NewTicker(hb)
	defer tick.Stop()
	// Rotate, mode change, trash or expiry end the stream.
	valid := func() bool {
		_, _, err := s.signer.Verify(r.Context(), s.deps.DB, token, s.deps.Now())
		return err == nil
	}
	for {
		select {
		case <-r.Context().Done():
			return
		case v := <-events:
			if !valid() {
				return
			}
			_, _ = fmt.Fprintf(w, "event: version\ndata: %s\n\n", strconv.FormatInt(v, 10))
		case <-tick.C:
			if !valid() {
				return
			}
			_, _ = fmt.Fprint(w, ": ping\n\n")
		}
		if rc.Flush() != nil {
			return
		}
	}
}
