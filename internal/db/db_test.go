package db

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"testing"
)

func openTest(t *testing.T) *DB {
	t.Helper()
	d, err := Open(filepath.Join(t.TempDir(), "meta.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	return d
}

func TestMigrateIdempotent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "meta.sqlite")
	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	d.Close()
	d, err = Open(path) // second open re-runs the migrator
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	var n int
	if err := d.QueryRow(`SELECT COUNT(*) FROM schema_migrations`).Scan(&n); err != nil || n != 4 {
		t.Fatalf("schema_migrations rows = %d, err %v", n, err)
	}
	for _, table := range []string{"tokens", "sessions", "pages", "versions", "version_files", "blobs", "page_tags", "page_views_daily", "comments", "page_data", "secrets", "secret_pages"} {
		if err := d.QueryRow(`SELECT COUNT(*) FROM ` + table).Scan(&n); err != nil {
			t.Errorf("table %s: %v", table, err)
		}
	}
	var mode string
	d.QueryRow(`PRAGMA journal_mode`).Scan(&mode)
	if mode != "wal" {
		t.Errorf("journal_mode = %q", mode)
	}
	var fk int
	d.QueryRow(`PRAGMA foreign_keys`).Scan(&fk)
	if fk != 1 {
		t.Errorf("foreign_keys = %d", fk)
	}
}

func TestTokens(t *testing.T) {
	d, ctx := openTest(t), context.Background()
	id, err := d.CreateToken(ctx, "laptop", "pa_ab12", "hash1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.CreateToken(ctx, "laptop", "pa_zz", "hash2"); err == nil {
		t.Error("duplicate label accepted")
	}
	tok, err := d.GetTokenByHash(ctx, "hash1")
	if err != nil || tok.ID != id || tok.Label != "laptop" || tok.RevokedAt != nil || tok.LastUsedAt != nil {
		t.Fatalf("got %+v, %v", tok, err)
	}
	if _, err := d.GetTokenByHash(ctx, "nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("want ErrNotFound, got %v", err)
	}
	if err := d.TouchToken(ctx, id); err != nil {
		t.Fatal(err)
	}
	if err := d.RevokeToken(ctx, "laptop"); err != nil {
		t.Fatal(err)
	}
	if err := d.RevokeToken(ctx, "ghost"); !errors.Is(err, ErrNotFound) {
		t.Errorf("want ErrNotFound, got %v", err)
	}
	list, err := d.ListTokens(ctx)
	if err != nil || len(list) != 1 || list[0].RevokedAt == nil || list[0].LastUsedAt == nil {
		t.Fatalf("list = %+v, %v", list, err)
	}
}

func TestListPagesQueryTag(t *testing.T) {
	d, ctx := openTest(t), context.Background()
	a, _ := d.CreatePage(ctx, "alpha", "Alpha", nil)
	if _, err := d.CreatePage(ctx, "beta", "Beta", nil); err != nil {
		t.Fatal(err)
	}
	if err := d.SetPageTags(ctx, a, []string{"finance"}); err != nil {
		t.Fatal(err)
	}
	got, err := d.ListPagesQuery(ctx, PageQuery{Query: "finance"})
	if err != nil || len(got) != 1 || got[0].Slug != "alpha" {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestSessions(t *testing.T) {
	d, ctx := openTest(t), context.Background()
	if err := d.CreateSession(ctx, "h1", 1000, "ua"); err != nil {
		t.Fatal(err)
	}
	if err := d.CreateSession(ctx, "h2", 5000, "ua"); err != nil {
		t.Fatal(err)
	}
	s, err := d.GetSession(ctx, "h1")
	if err != nil || s.ExpiresAt != 1000 || s.UserAgent != "ua" {
		t.Fatalf("got %+v, %v", s, err)
	}
	if err := d.TouchSession(ctx, "h1"); err != nil {
		t.Fatal(err)
	}
	n, err := d.DeleteExpiredSessions(ctx, 2000)
	if err != nil || n != 1 {
		t.Fatalf("expired deleted = %d, %v", n, err)
	}
	if _, err := d.GetSession(ctx, "h1"); !errors.Is(err, ErrNotFound) {
		t.Errorf("want ErrNotFound, got %v", err)
	}
	if err := d.DeleteSession(ctx, "h2"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.GetSession(ctx, "h2"); !errors.Is(err, ErrNotFound) {
		t.Errorf("want ErrNotFound, got %v", err)
	}
}

func TestPagesVersionsFiles(t *testing.T) {
	d, ctx := openTest(t), context.Background()
	tok, _ := d.CreateToken(ctx, "t", "p", "h")

	id, err := d.CreatePage(ctx, "hello", "Hello", &tok)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.CreatePage(ctx, "hello", "Dup", nil); err == nil {
		t.Error("duplicate slug accepted")
	}
	p, err := d.GetPageBySlug(ctx, "hello")
	if err != nil || p.ID != id || p.ShareMode != SharePrivate || p.ShareEpoch != 1 || p.CurrentVersion != 0 ||
		p.CreatedByToken == nil || *p.CreatedByToken != tok {
		t.Fatalf("got %+v, %v", p, err)
	}
	if _, err := d.GetPageBySlug(ctx, "nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("want ErrNotFound, got %v", err)
	}

	// versions: numbers strictly increase from 1
	for i := int64(1); i <= 3; i++ {
		v, err := d.CreateVersion(ctx, Version{PageID: id, ManifestHash: "m", Kind: "html", Entry: "index.html", Title: "T", SizeBytes: 10, FileCount: 1, TokenID: &tok})
		if err != nil || v.Number != i {
			t.Fatalf("version %d: %+v, %v", i, v, err)
		}
	}
	latest, err := d.LatestVersion(ctx, id)
	if err != nil || latest.Number != 3 {
		t.Fatalf("latest = %+v, %v", latest, err)
	}
	vs, _ := d.ListVersions(ctx, id)
	if len(vs) != 3 || vs[0].Number != 3 {
		t.Errorf("list = %+v", vs)
	}
	v2, err := d.GetVersion(ctx, id, 2)
	if err != nil || v2.Number != 2 {
		t.Fatalf("get v2 = %+v, %v", v2, err)
	}
	if _, err := d.GetVersion(ctx, id, 9); !errors.Is(err, ErrNotFound) {
		t.Errorf("want ErrNotFound, got %v", err)
	}

	// files + blobs
	files := []VersionFile{
		{Path: "index.html", BlobSHA256: "aa", Size: 5, ContentType: "text/html"},
		{Path: "a.css", BlobSHA256: "bb", Size: 3, ContentType: "text/css", Role: "rendered"},
	}
	if err := d.InsertVersionFiles(ctx, v2.ID, files); err != nil {
		t.Fatal(err)
	}
	got, err := d.ListVersionFiles(ctx, v2.ID)
	if err != nil || len(got) != 2 || got[0].Path != "a.css" || got[0].Role != "rendered" || got[1].Role != "source" {
		t.Fatalf("files = %+v, %v", got, err)
	}
	if f, err := d.GetVersionFile(ctx, v2.ID, "index.html"); err != nil || f.BlobSHA256 != "aa" {
		t.Fatalf("file = %+v, %v", f, err)
	}
	for _, b := range []string{"aa", "bb", "cc"} {
		if err := d.UpsertBlob(ctx, b, 1); err != nil {
			t.Fatal(err)
		}
	}
	if err := d.UpsertBlob(ctx, "aa", 1); err != nil { // idempotent
		t.Fatal(err)
	}
	unref, err := d.ListUnreferencedBlobs(ctx, now()+10)
	if err != nil || len(unref) != 1 || unref[0].SHA256 != "cc" {
		t.Fatalf("unreferenced = %+v, %v", unref, err)
	}
	if unref, _ := d.ListUnreferencedBlobs(ctx, 1); len(unref) != 0 {
		t.Errorf("fresh blob listed as garbage: %+v", unref)
	}
	if err := d.DeleteBlob(ctx, "cc"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.GetBlob(ctx, "cc"); !errors.Is(err, ErrNotFound) {
		t.Errorf("want ErrNotFound, got %v", err)
	}

	// tags
	if err := d.SetPageTags(ctx, id, []string{"b", "a", "a"}); err != nil {
		t.Fatal(err)
	}
	tags, _ := d.ListPageTags(ctx, id)
	if !reflect.DeepEqual(tags, []string{"a", "b"}) {
		t.Errorf("tags = %v", tags)
	}
	if err := d.SetPageTags(ctx, id, []string{"c"}); err != nil {
		t.Fatal(err)
	}
	tags, _ = d.ListPageTags(ctx, id)
	if !reflect.DeepEqual(tags, []string{"c"}) {
		t.Errorf("tags = %v", tags)
	}

	// update
	title, mode, pw := "New", ShareLink, "ph"
	cur, exp, idle := int64(2), int64(99999), true
	if err := d.UpdatePage(ctx, id, PagePatch{Title: &title, ShareMode: &mode, PasswordHash: &pw, BumpEpoch: true,
		CurrentVersion: &cur, ExpiresAt: &exp, IdleExempt: &idle, UpdatedByToken: &tok}); err != nil {
		t.Fatal(err)
	}
	p, _ = d.GetPageByID(ctx, id)
	if p.Title != "New" || p.ShareMode != ShareLink || p.PasswordHash != "ph" || p.ShareEpoch != 2 ||
		p.CurrentVersion != 2 || p.ExpiresAt == nil || *p.ExpiresAt != 99999 || !p.IdleExempt {
		t.Fatalf("after update: %+v", p)
	}
	if err := d.UpdatePage(ctx, id, PagePatch{ClearExpiresAt: true}); err != nil {
		t.Fatal(err)
	}
	p, _ = d.GetPageByID(ctx, id)
	if p.ExpiresAt != nil || p.Title != "New" {
		t.Fatalf("after clear: %+v", p)
	}
	if err := d.UpdatePage(ctx, 9999, PagePatch{}); !errors.Is(err, ErrNotFound) {
		t.Errorf("want ErrNotFound, got %v", err)
	}
	if err := d.TouchPageViewed(ctx, id, 1234); err != nil {
		t.Fatal(err)
	}

	// list, filters, trash, restore
	id2, _ := d.CreatePage(ctx, "other_page", "Something else", nil)
	d.SetPageTags(ctx, id2, []string{"c", "x"})
	if l, _ := d.ListPages(ctx, PageFilter{}); len(l) != 2 {
		t.Errorf("live = %d", len(l))
	}
	if l, _ := d.ListPages(ctx, PageFilter{Tag: "x"}); len(l) != 1 || l[0].ID != id2 {
		t.Errorf("tag x = %+v", l)
	}
	if l, _ := d.ListPages(ctx, PageFilter{Tag: "c"}); len(l) != 2 {
		t.Errorf("tag c = %d", len(l))
	}
	if l, _ := d.ListPages(ctx, PageFilter{Query: "else"}); len(l) != 1 {
		t.Errorf("query else = %d", len(l))
	}
	if l, _ := d.ListPages(ctx, PageFilter{Query: "_"}); len(l) != 1 { // underscore is literal
		t.Errorf("query _ = %d", len(l))
	}
	if l, _ := d.ListPages(ctx, PageFilter{Limit: 1}); len(l) != 1 {
		t.Errorf("limit = %d", len(l))
	}
	if err := d.TrashPage(ctx, id2, TrashManual); err != nil {
		t.Fatal(err)
	}
	if l, _ := d.ListPages(ctx, PageFilter{}); len(l) != 1 {
		t.Errorf("live after trash = %d", len(l))
	}
	tr, _ := d.ListPages(ctx, PageFilter{Trashed: true})
	if len(tr) != 1 || tr[0].TrashReason != TrashManual || tr[0].TrashedAt == nil {
		t.Errorf("trashed = %+v", tr)
	}
	if err := d.RestorePage(ctx, id2); err != nil {
		t.Fatal(err)
	}
	p2, _ := d.GetPageByID(ctx, id2)
	if p2.TrashedAt != nil || p2.TrashReason != "" {
		t.Errorf("restore: %+v", p2)
	}

	// purge cascades
	if err := d.DeletePage(ctx, id); err != nil {
		t.Fatal(err)
	}
	var n int
	d.QueryRow(`SELECT (SELECT COUNT(*) FROM versions) + (SELECT COUNT(*) FROM version_files) + (SELECT COUNT(*) FROM page_tags WHERE page_id = ?)`, id).Scan(&n)
	if n != 0 {
		t.Errorf("cascade left %d rows", n)
	}
	if err := d.DeletePage(ctx, id); !errors.Is(err, ErrNotFound) {
		t.Errorf("want ErrNotFound, got %v", err)
	}
	// blobs now unreferenced
	unref, _ = d.ListUnreferencedBlobs(ctx, now()+10)
	if len(unref) != 2 {
		t.Errorf("unreferenced after purge = %d", len(unref))
	}
}
