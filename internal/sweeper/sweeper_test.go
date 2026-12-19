package sweeper

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ianwijma/personal-artifact/internal/blob"
	"github.com/ianwijma/personal-artifact/internal/config"
	"github.com/ianwijma/personal-artifact/internal/db"
)

type env struct {
	t   *testing.T
	d   *db.DB
	b   blob.Store
	cfg config.Config
	now time.Time
	s   *Sweeper
}

func newEnv(t *testing.T, mut func(*config.Config)) *env {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "meta.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	e := &env{t: t, d: d, b: blob.NewMem(), now: time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)}
	e.cfg = config.Config{TrashDays: 7, SweepInterval: time.Hour, BackupInterval: 6 * time.Hour, BackupKeep: 2}
	if mut != nil {
		mut(&e.cfg)
	}
	e.s = New(Deps{
		Config: e.cfg, DB: d, Blob: e.b,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Now:    func() time.Time { return e.now },
	})
	return e
}

func (e *env) run() {
	e.t.Helper()
	if err := e.s.RunOnce(context.Background()); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) exec(q string, args ...any) {
	e.t.Helper()
	if _, err := e.d.Exec(q, args...); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) page(slug string) int64 {
	e.t.Helper()
	id, err := e.d.CreatePage(context.Background(), slug, slug, nil)
	if err != nil {
		e.t.Fatal(err)
	}
	e.exec(`UPDATE pages SET created_at = ? WHERE id = ?`, e.now.Unix(), id)
	return id
}

func (e *env) get(id int64) (db.Page, bool) {
	p, err := e.d.GetPageByID(context.Background(), id)
	if err == db.ErrNotFound {
		return db.Page{}, false
	}
	if err != nil {
		e.t.Fatal(err)
	}
	return p, true
}

func TestViewsRetention(t *testing.T) {
	e := newEnv(t, nil)
	id := e.page("p")
	old := e.now.AddDate(0, 0, -401).Format("2006-01-02")
	keep := e.now.AddDate(0, 0, -399).Format("2006-01-02")
	e.exec(`INSERT INTO page_views_daily (page_id, day, views, uniques) VALUES (?, ?, 5, 2), (?, ?, 3, 1)`, id, old, id, keep)
	e.run()
	rows, err := e.d.ViewDays(context.Background(), id, "2000-01-01")
	if err != nil || len(rows) != 1 || rows[0].Day != keep {
		t.Errorf("rows after retention = %+v, err %v", rows, err)
	}
}

func TestExpire(t *testing.T) {
	e := newEnv(t, nil)
	past, future, none := e.page("past"), e.page("future"), e.page("none")
	e.exec(`UPDATE pages SET expires_at = ? WHERE id = ?`, e.now.Add(-time.Minute).Unix(), past)
	e.exec(`UPDATE pages SET expires_at = ? WHERE id = ?`, e.now.Add(time.Hour).Unix(), future)
	e.run()
	if p, _ := e.get(past); p.TrashedAt == nil || p.TrashReason != db.TrashExpired {
		t.Fatalf("past not expired: %+v", p)
	}
	for _, id := range []int64{future, none} {
		if p, _ := e.get(id); p.TrashedAt != nil {
			t.Fatalf("page %d wrongly trashed", id)
		}
	}
	// The audit log has one system entry for the expired page (D52).
	log, err := e.d.ListAudit(context.Background(), db.AuditQuery{})
	if err != nil || len(log) != 1 || log[0].Actor != db.ActorSystem || log[0].Action != "page.trash" ||
		log[0].Slug != "past" || log[0].Details != `{"reason":"expired"}` {
		t.Fatalf("audit = %+v, err %v", log, err)
	}
}

func TestIdle(t *testing.T) {
	setup := func(e *env) (stale, viewed, exempt, expiring int64) {
		stale, viewed, exempt, expiring = e.page("stale"), e.page("viewed"), e.page("exempt"), e.page("expiring")
		old := e.now.AddDate(0, 0, -40).Unix()
		e.exec(`UPDATE pages SET created_at = ?`, old)
		e.exec(`UPDATE pages SET last_viewed_at = ? WHERE id = ?`, e.now.AddDate(0, 0, -1).Unix(), viewed)
		e.exec(`UPDATE pages SET idle_exempt = 1 WHERE id = ?`, exempt)
		e.exec(`UPDATE pages SET expires_at = ? WHERE id = ?`, e.now.AddDate(0, 0, 10).Unix(), expiring)
		return
	}
	t.Run("off", func(t *testing.T) {
		e := newEnv(t, nil)
		stale, _, _, _ := setup(e)
		e.run()
		if p, _ := e.get(stale); p.TrashedAt != nil {
			t.Fatal("idle trashed while disabled")
		}
	})
	t.Run("on", func(t *testing.T) {
		e := newEnv(t, func(c *config.Config) { c.IdleDays = 30 })
		stale, viewed, exempt, expiring := setup(e)
		e.run()
		if p, _ := e.get(stale); p.TrashedAt == nil || p.TrashReason != db.TrashIdle {
			t.Fatalf("stale not idle-trashed: %+v", p)
		}
		for _, id := range []int64{viewed, exempt, expiring} {
			if p, _ := e.get(id); p.TrashedAt != nil {
				t.Fatalf("page %d wrongly trashed", id)
			}
		}
	})
}

func (e *env) addVersion(pageID int64, sha string) {
	e.t.Helper()
	ctx := context.Background()
	v, err := e.d.CreateVersion(ctx, db.Version{PageID: pageID, Kind: "html", Entry: "index.html", Title: "t", SizeBytes: 1, FileCount: 1})
	if err != nil {
		e.t.Fatal(err)
	}
	if err := e.d.InsertVersionFiles(ctx, v.ID, []db.VersionFile{{Path: "index.html", BlobSHA256: sha, Size: 1, ContentType: "text/html"}}); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) blob(sha string, created time.Time) {
	e.t.Helper()
	if err := e.d.UpsertBlob(context.Background(), sha, 1); err != nil {
		e.t.Fatal(err)
	}
	e.exec(`UPDATE blobs SET created_at = ? WHERE sha256 = ?`, created.Unix(), sha)
	if err := e.b.Put(context.Background(), blob.BlobKey(sha), strings.NewReader("x"), 1, "text/plain"); err != nil {
		e.t.Fatal(err)
	}
}

func TestPurge(t *testing.T) {
	e := newEnv(t, nil)
	ctx := context.Background()
	old, recent, live := e.page("old"), e.page("recent"), e.page("live")
	e.addVersion(old, "aa11")
	if err := e.d.SetPageTags(ctx, old, []string{"x"}); err != nil {
		t.Fatal(err)
	}
	e.exec(`UPDATE pages SET trashed_at = ?, trash_reason = 'manual' WHERE id = ?`, e.now.AddDate(0, 0, -8).Unix(), old)
	e.exec(`UPDATE pages SET trashed_at = ?, trash_reason = 'manual' WHERE id = ?`, e.now.AddDate(0, 0, -3).Unix(), recent)
	e.run()
	if _, ok := e.get(old); ok {
		t.Fatal("old page not purged")
	}
	for _, id := range []int64{recent, live} {
		if _, ok := e.get(id); !ok {
			t.Fatalf("page %d purged", id)
		}
	}
	var n int
	for _, q := range []string{`SELECT COUNT(*) FROM versions`, `SELECT COUNT(*) FROM version_files`, `SELECT COUNT(*) FROM page_tags`} {
		if err := e.d.QueryRow(q).Scan(&n); err != nil || n != 0 {
			t.Fatalf("%s = %d, %v", q, n, err)
		}
	}
}

func TestBlobGC(t *testing.T) {
	e := newEnv(t, nil)
	ctx := context.Background()
	p := e.page("p")
	e.addVersion(p, "ref1")
	e.blob("ref1", e.now.Add(-3*time.Hour))
	e.blob("orph", e.now.Add(-3*time.Hour))
	e.blob("fresh", e.now.Add(-10*time.Minute))
	e.run()
	exists := func(sha string) bool {
		ok, err := e.b.Exists(ctx, blob.BlobKey(sha))
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	if !exists("ref1") || !exists("fresh") || exists("orph") {
		t.Fatalf("objects: ref1=%v fresh=%v orph=%v", exists("ref1"), exists("fresh"), exists("orph"))
	}
	if _, err := e.d.GetBlob(ctx, "orph"); err != db.ErrNotFound {
		t.Fatalf("orph row: %v", err)
	}
	if _, err := e.d.GetBlob(ctx, "ref1"); err != nil {
		t.Fatalf("ref1 row: %v", err)
	}
}

func TestSessions(t *testing.T) {
	e := newEnv(t, nil)
	ctx := context.Background()
	if err := e.d.CreateSession(ctx, "dead", e.now.Add(-time.Hour).Unix(), "ua"); err != nil {
		t.Fatal(err)
	}
	if err := e.d.CreateSession(ctx, "alive", e.now.Add(time.Hour).Unix(), "ua"); err != nil {
		t.Fatal(err)
	}
	e.run()
	if _, err := e.d.GetSession(ctx, "dead"); err != db.ErrNotFound {
		t.Fatalf("dead: %v", err)
	}
	if _, err := e.d.GetSession(ctx, "alive"); err != nil {
		t.Fatalf("alive: %v", err)
	}
}

func (e *env) backups() []string {
	e.t.Helper()
	var keys []string
	if err := e.b.List(context.Background(), blob.BackupPrefix, func(k string) error {
		keys = append(keys, k)
		return nil
	}); err != nil {
		e.t.Fatal(err)
	}
	return keys
}

func TestBackupRotation(t *testing.T) {
	e := newEnv(t, nil) // interval 6h, keep 2
	e.run()
	if n := len(e.backups()); n != 1 {
		t.Fatalf("after first run: %d backups", n)
	}
	e.now = e.now.Add(time.Hour)
	e.run()
	if n := len(e.backups()); n != 1 {
		t.Fatalf("interval not respected: %d backups", n)
	}
	for i := 0; i < 3; i++ {
		e.now = e.now.Add(7 * time.Hour)
		e.run()
	}
	keys := e.backups()
	if len(keys) != 2 {
		t.Fatalf("keep=2 but %d backups: %v", len(keys), keys)
	}
	if keys[1] != blob.BackupKey(e.now) {
		t.Fatalf("newest not kept: %v", keys)
	}
}

func TestBackupDisabled(t *testing.T) {
	e := newEnv(t, func(c *config.Config) { c.BackupInterval = 0 })
	e.run()
	if n := len(e.backups()); n != 0 {
		t.Fatalf("%d backups while disabled", n)
	}
}
