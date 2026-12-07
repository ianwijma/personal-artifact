package sweeper

import (
	"context"
	"log/slog"
	"time"

	"github.com/ianwijma/personal-artifact/internal/blob"
	"github.com/ianwijma/personal-artifact/internal/config"
	"github.com/ianwijma/personal-artifact/internal/db"
)

// Deps are the sweeper's dependencies.
type Deps struct {
	Config config.Config
	DB     *db.DB
	Blob   blob.Store
	Logger *slog.Logger
	Now    func() time.Time
}

// Sweeper runs the clean-up and backup jobs.
type Sweeper struct {
	deps Deps
}

// New builds the sweeper.
func New(d Deps) *Sweeper {
	if d.Now == nil {
		d.Now = time.Now
	}
	return &Sweeper{deps: d}
}

// Run blocks until ctx is done. Stub: does nothing. Filled in by T14.
func (s *Sweeper) Run(ctx context.Context) {
	<-ctx.Done()
}
