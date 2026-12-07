package sweeper

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/ianwijma/personal-artifact/internal/blob"
	"github.com/ianwijma/personal-artifact/internal/config"
	"github.com/ianwijma/personal-artifact/internal/db"
)

// blobGrace protects in-flight uploads from blob GC.
const blobGrace = time.Hour

// Deps are the sweeper's dependencies.
type Deps struct {
	Config config.Config
	DB     *db.DB
	Blob   blob.Store
	Logger *slog.Logger
	Now    func() time.Time
	// BlobMu is shared with the API: GC holds Lock, publish holds RLock.
	BlobMu *sync.RWMutex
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
	if d.Logger == nil {
		d.Logger = slog.Default()
	}
	if d.BlobMu == nil {
		d.BlobMu = &sync.RWMutex{}
	}
	return &Sweeper{deps: d}
}

// Run sweeps once at start, then every PA_SWEEP_INTERVAL, until ctx is done.
func (s *Sweeper) Run(ctx context.Context) {
	s.runLogged(ctx)
	t := time.NewTicker(s.deps.Config.SweepInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.runLogged(ctx)
		}
	}
}

func (s *Sweeper) runLogged(ctx context.Context) {
	if err := s.RunOnce(ctx); err != nil && ctx.Err() == nil {
		s.deps.Logger.Error("sweep finished with errors", "err", err)
	}
}

// RunOnce runs every step in order. A failing step is logged and does not
// stop the others; all errors are joined in the result.
func (s *Sweeper) RunOnce(ctx context.Context) error {
	steps := []struct {
		name string
		fn   func(context.Context, time.Time) error
	}{
		{"expire", s.expire},
		{"idle", s.idle},
		{"purge", s.purge},
		{"blob_gc", s.blobGC},
		{"sessions", s.sessions},
		{"views", s.views},
		{"backup", s.backup},
	}
	now := s.deps.Now()
	var errs []error
	for _, st := range steps {
		if err := st.fn(ctx, now); err != nil {
			s.deps.Logger.Error("sweep step failed", "step", st.name, "err", err)
			errs = append(errs, fmt.Errorf("%s: %w", st.name, err))
		}
	}
	return errors.Join(errs...)
}

func (s *Sweeper) expire(ctx context.Context, now time.Time) error {
	n, err := s.deps.DB.SweepExpirePages(ctx, now.Unix())
	if err == nil && n > 0 {
		s.deps.Logger.Info("sweep: pages expired", "count", n)
	}
	return err
}

func (s *Sweeper) idle(ctx context.Context, now time.Time) error {
	days := s.deps.Config.IdleDays
	if days <= 0 {
		return nil
	}
	cutoff := now.AddDate(0, 0, -days).Unix()
	n, err := s.deps.DB.SweepIdlePages(ctx, now.Unix(), cutoff)
	if err == nil && n > 0 {
		s.deps.Logger.Info("sweep: pages trashed as idle", "count", n)
	}
	return err
}

func (s *Sweeper) purge(ctx context.Context, now time.Time) error {
	cutoff := now.AddDate(0, 0, -s.deps.Config.TrashDays).Unix()
	n, err := s.deps.DB.SweepPurgePages(ctx, cutoff)
	if err == nil && n > 0 {
		s.deps.Logger.Info("sweep: pages purged", "count", n)
	}
	return err
}

func (s *Sweeper) blobGC(ctx context.Context, now time.Time) error {
	s.deps.BlobMu.Lock()
	defer s.deps.BlobMu.Unlock()
	blobs, err := s.deps.DB.ListUnreferencedBlobs(ctx, now.Add(-blobGrace).Unix())
	if err != nil {
		return err
	}
	var errs []error
	removed := 0
	for _, b := range blobs {
		// Row first (re-checks references); object only if the row went.
		ok, err := s.deps.DB.DeleteBlobIfUnreferenced(ctx, b.SHA256)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if !ok {
			continue
		}
		if err := s.deps.Blob.Delete(ctx, blob.BlobKey(b.SHA256)); err != nil && !blob.IsNotFound(err) {
			errs = append(errs, err)
			continue
		}
		removed++
	}
	if removed > 0 {
		s.deps.Logger.Info("sweep: blobs collected", "count", removed)
	}
	return errors.Join(errs...)
}

func (s *Sweeper) sessions(ctx context.Context, now time.Time) error {
	_, err := s.deps.DB.DeleteExpiredSessions(ctx, now.Unix())
	return err
}

// viewsRetentionDays is how long daily view rows are kept (spec section 17).
const viewsRetentionDays = 400

func (s *Sweeper) views(ctx context.Context, now time.Time) error {
	_, err := s.deps.DB.DeleteViewsBefore(ctx, now.UTC().AddDate(0, 0, -viewsRetentionDays).Format("2006-01-02"))
	return err
}

// backup writes a VACUUM INTO copy when the newest backup is older than
// PA_BACKUP_INTERVAL, then keeps the newest PA_BACKUP_KEEP.
func (s *Sweeper) backup(ctx context.Context, now time.Time) error {
	cfg := s.deps.Config
	if cfg.BackupInterval <= 0 {
		return nil
	}
	var keys []string
	if err := s.deps.Blob.List(ctx, blob.BackupPrefix, func(k string) error {
		keys = append(keys, k)
		return nil
	}); err != nil {
		return err
	}
	sort.Strings(keys) // timestamped names sort chronologically
	if len(keys) > 0 {
		if last, ok := backupTime(keys[len(keys)-1]); ok && now.Sub(last) < cfg.BackupInterval {
			return nil
		}
	}

	dir, err := os.MkdirTemp("", "pa-backup-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	tmp := filepath.Join(dir, "meta.sqlite")
	if err := s.deps.DB.VacuumInto(ctx, tmp); err != nil {
		return err
	}
	f, err := os.Open(tmp)
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	key := blob.BackupKey(now)
	if err := s.deps.Blob.Put(ctx, key, f, st.Size(), "application/vnd.sqlite3"); err != nil {
		return err
	}
	s.deps.Logger.Info("sweep: backup written", "key", key)

	keys = append(keys, key)
	sort.Strings(keys)
	keys = dedupe(keys)
	var errs []error
	for len(keys) > cfg.BackupKeep {
		if err := s.deps.Blob.Delete(ctx, keys[0]); err != nil && !blob.IsNotFound(err) {
			errs = append(errs, err)
		}
		keys = keys[1:]
	}
	return errors.Join(errs...)
}

func backupTime(key string) (time.Time, bool) {
	name := strings.TrimSuffix(strings.TrimPrefix(key, blob.BackupPrefix+"meta-"), ".sqlite")
	t, err := time.Parse("20060102T150405", name)
	return t, err == nil
}

func dedupe(sorted []string) []string {
	out := sorted[:0]
	for i, k := range sorted {
		if i == 0 || k != sorted[i-1] {
			out = append(out, k)
		}
	}
	return out
}
