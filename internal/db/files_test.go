package db

import (
	"context"
	"errors"
	"testing"
)

func TestPageFiles(t *testing.T) {
	d := openTest(t)
	ctx := context.Background()
	id, err := d.CreatePage(ctx, "p", "P", nil)
	if err != nil {
		t.Fatal(err)
	}

	f, err := d.PutPageFile(ctx, id, PageFile{Name: "a.webm", BlobSHA256: "aa", Size: 60, ContentType: "audio/webm"}, 100)
	if err != nil || f.CreatedAt == 0 || f.UpdatedAt == 0 {
		t.Fatalf("put: %+v %v", f, err)
	}
	// quota: 60 + 50 > 100
	if _, err := d.PutPageFile(ctx, id, PageFile{Name: "b", BlobSHA256: "bb", Size: 50, ContentType: "x/y"}, 100); !errors.Is(err, ErrQuota) {
		t.Fatalf("quota: %v", err)
	}
	// the refused blob still has a row (so blob GC finds it), but no file
	var rows int
	if err := d.QueryRowContext(ctx, `SELECT COUNT(*) FROM blobs WHERE sha256 = 'bb'`).Scan(&rows); err != nil || rows != 1 {
		t.Fatalf("blob row after quota: %d %v", rows, err)
	}
	if _, err := d.GetPageFile(ctx, id, "b"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("file after quota: %v", err)
	}
	// replacing a file counts only the new size
	if _, err := d.PutPageFile(ctx, id, PageFile{Name: "a.webm", BlobSHA256: "cc", Size: 90, ContentType: "audio/webm"}, 100); err != nil {
		t.Fatalf("replace: %v", err)
	}
	if _, err := d.PutPageFile(ctx, id, PageFile{Name: "b", BlobSHA256: "bb", Size: 10, ContentType: "x/y"}, 100); err != nil {
		t.Fatalf("second: %v", err)
	}
	got, err := d.GetPageFile(ctx, id, "a.webm")
	if err != nil || got.BlobSHA256 != "cc" || got.Size != 90 {
		t.Fatalf("get: %+v %v", got, err)
	}
	list, err := d.ListPageFiles(ctx, id)
	if err != nil || len(list) != 2 || list[0].Name != "a.webm" || list[1].Name != "b" {
		t.Fatalf("list: %+v %v", list, err)
	}
	if n, b, err := d.PageFilesUsage(ctx, id); err != nil || n != 2 || b != 100 {
		t.Fatalf("usage: %d %d %v", n, b, err)
	}

	// Blob GC: a blob used by a stored file is referenced; the replaced one is not.
	if _, err := d.ExecContext(ctx, `UPDATE blobs SET created_at = 1`); err != nil {
		t.Fatal(err)
	}
	un, err := d.ListUnreferencedBlobs(ctx, 1<<40)
	if err != nil || len(un) != 1 || un[0].SHA256 != "aa" {
		t.Fatalf("unreferenced: %+v %v", un, err)
	}
	if ok, err := d.DeleteBlobIfUnreferenced(ctx, "cc"); err != nil || ok {
		t.Fatalf("referenced blob deleted: %v %v", ok, err)
	}

	if err := d.DeletePageFile(ctx, id, "b"); err != nil {
		t.Fatal(err)
	}
	if err := d.DeletePageFile(ctx, id, "b"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete twice: %v", err)
	}
	if n, err := d.ClearPageFiles(ctx, id); err != nil || n != 1 {
		t.Fatalf("clear: %d %v", n, err)
	}

	// Purging the page removes its file rows.
	if _, err := d.PutPageFile(ctx, id, PageFile{Name: "z", BlobSHA256: "zz", Size: 1, ContentType: "x/y"}, 0); err != nil {
		t.Fatal(err)
	}
	if err := d.DeletePage(ctx, id); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := d.QueryRow(`SELECT COUNT(*) FROM page_files`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("rows after purge: %d %v", n, err)
	}
}

func TestPageSettings(t *testing.T) {
	d := openTest(t)
	ctx := context.Background()
	id, _ := d.CreatePage(ctx, "p", "P", nil)
	p, _ := d.GetPageByID(ctx, id)
	if p.Allow != "" || p.FilesMaxFileMB != nil || p.FilesMaxPageMB != nil || p.Allows(PermMicrophone) {
		t.Fatalf("defaults: %+v", p)
	}
	allow, n := PermMicrophone, int64(25)
	if err := d.UpdatePage(ctx, id, PagePatch{Allow: &allow, FilesMaxFileMB: &n}); err != nil {
		t.Fatal(err)
	}
	p, _ = d.GetPageByID(ctx, id)
	if !p.Allows(PermMicrophone) || p.FilesMaxFileMB == nil || *p.FilesMaxFileMB != 25 || p.FilesMaxPageMB != nil {
		t.Fatalf("set: %+v", p)
	}
	if err := d.UpdatePage(ctx, id, PagePatch{ClearFilesMaxFileMB: true}); err != nil {
		t.Fatal(err)
	}
	if p, _ = d.GetPageByID(ctx, id); p.FilesMaxFileMB != nil {
		t.Fatalf("clear: %+v", p)
	}
	if !(PagePatch{UpdatedByToken: &n}).Empty() || (PagePatch{Allow: &allow}).Empty() {
		t.Error("PagePatch.Empty")
	}
}
