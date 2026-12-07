package api

import (
	"log/slog"
	"net/http"
	"time"

	"github.com/ianwijma/personal-artifact/internal/auth"
	"github.com/ianwijma/personal-artifact/internal/blob"
	"github.com/ianwijma/personal-artifact/internal/config"
	"github.com/ianwijma/personal-artifact/internal/db"
)

// Deps are the API's dependencies. Later tasks add fields (auth, ingest, ...).
type Deps struct {
	Config config.Config
	DB     *db.DB
	Blob   blob.Store
	Logger *slog.Logger
	Now    func() time.Time
	Auth   *auth.Auth
}

// API serves /api/v1.
type API struct {
	deps Deps
}

// New builds the API.
func New(d Deps) *API {
	if d.Now == nil {
		d.Now = time.Now
	}
	return &API{deps: d}
}

// Handler returns the handler for every /api/v1/ path.
// Stub: answers 501 in the section 4 error format. Filled in by T10+.
func (a *API) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotImplemented)
		_, _ = w.Write([]byte(`{"error":{"code":"not_implemented","message":"not implemented"}}` + "\n"))
	})
}
