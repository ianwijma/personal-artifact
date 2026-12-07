package content

import (
	"log/slog"
	"net/http"
	"time"

	"github.com/ianwijma/personal-artifact/internal/auth"
	"github.com/ianwijma/personal-artifact/internal/blob"
	"github.com/ianwijma/personal-artifact/internal/config"
	"github.com/ianwijma/personal-artifact/internal/db"
)

// Deps are the content server's dependencies. Later tasks add fields.
type Deps struct {
	Config config.Config
	DB     *db.DB
	Blob   blob.Store
	Logger *slog.Logger
	Now    func() time.Time
	Auth   *auth.Auth
}

// Server serves /page/ and /_pa/.
type Server struct {
	deps Deps
}

// New builds the content server.
func New(d Deps) *Server {
	if d.Now == nil {
		d.Now = time.Now
	}
	return &Server{deps: d}
}

// Handler returns the handler for every /page/ and /_pa/ path.
// Stub: 404. Filled in by T12+.
func (s *Server) Handler() http.Handler {
	return http.NotFoundHandler()
}
