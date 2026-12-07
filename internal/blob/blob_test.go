package blob

import (
	"context"
	"errors"
	"io"
	"sort"
	"strings"
	"testing"
	"time"
)

func TestKeys(t *testing.T) {
	h := "ab" + strings.Repeat("c", 62)
	if got, want := BlobKey(h), "blobs/sha256/ab/"+h; got != want {
		t.Errorf("BlobKey = %q, want %q", got, want)
	}
	ts := time.Date(2026, 12, 7, 13, 4, 5, 0, time.UTC)
	if got, want := BackupKey(ts), "backups/meta-20261207T130405.sqlite"; got != want {
		t.Errorf("BackupKey = %q, want %q", got, want)
	}
}

func testStore(t *testing.T, s Store) {
	ctx := context.Background()
	if err := s.Ping(ctx); err != nil {
		t.Fatalf("ping: %v", err)
	}
	if ok, err := s.Exists(ctx, "blobs/sha256/aa/x"); err != nil || ok {
		t.Fatalf("exists before put = %v, %v", ok, err)
	}
	if _, _, err := s.Open(ctx, "blobs/sha256/aa/x"); !IsNotFound(err) {
		t.Fatalf("open missing: want not found, got %v", err)
	}
	if err := s.Put(ctx, "blobs/sha256/aa/x", strings.NewReader("hello world"), 11, "text/plain"); err != nil {
		t.Fatal(err)
	}
	if err := s.Put(ctx, "blobs/sha256/bb/y", strings.NewReader("y"), 1, "text/plain"); err != nil {
		t.Fatal(err)
	}
	if err := s.Put(ctx, "backups/meta-1.sqlite", strings.NewReader("b"), 1, ""); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.Exists(ctx, "blobs/sha256/aa/x"); err != nil || !ok {
		t.Fatalf("exists after put = %v, %v", ok, err)
	}

	r, attrs, err := s.Open(ctx, "blobs/sha256/aa/x")
	if err != nil {
		t.Fatal(err)
	}
	if attrs.Size != 11 {
		t.Errorf("size = %d", attrs.Size)
	}
	if _, err := r.Seek(6, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(r)
	r.Close()
	if string(b) != "world" {
		t.Errorf("after seek read %q", b)
	}

	var keys []string
	if err := s.List(ctx, "blobs/", func(k string) error { keys = append(keys, k); return nil }); err != nil {
		t.Fatal(err)
	}
	sort.Strings(keys)
	if len(keys) != 2 || keys[0] != "blobs/sha256/aa/x" || keys[1] != "blobs/sha256/bb/y" {
		t.Errorf("list = %v", keys)
	}
	stop := errors.New("stop")
	if err := s.List(ctx, "blobs/", func(string) error { return stop }); !errors.Is(err, stop) {
		t.Errorf("list callback error not returned: %v", err)
	}

	// overwrite
	if err := s.Put(ctx, "blobs/sha256/aa/x", strings.NewReader("new"), 3, "text/plain"); err != nil {
		t.Fatal(err)
	}
	r, _, _ = s.Open(ctx, "blobs/sha256/aa/x")
	b, _ = io.ReadAll(r)
	r.Close()
	if string(b) != "new" {
		t.Errorf("overwrite read %q", b)
	}

	if err := s.Delete(ctx, "blobs/sha256/aa/x"); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(ctx, "blobs/sha256/aa/x"); err != nil { // deleting a missing key is not an error
		t.Errorf("second delete: %v", err)
	}
	if ok, _ := s.Exists(ctx, "blobs/sha256/aa/x"); ok {
		t.Error("still exists after delete")
	}
}

func TestMem(t *testing.T) {
	testStore(t, NewMem())
}

func TestOpenMemURL(t *testing.T) {
	s, err := Open(context.Background(), "mem://")
	if err != nil {
		t.Fatal(err)
	}
	testStore(t, s)
}

func TestFile(t *testing.T) {
	dir := t.TempDir() + "/artifacts" // does not exist yet: create_dir
	s, err := Open(context.Background(), "file://"+dir)
	if err != nil {
		t.Fatal(err)
	}
	testStore(t, s)
}

func TestOpenBadURL(t *testing.T) {
	if _, err := Open(context.Background(), "nope://x"); err == nil {
		t.Error("expected error for unknown scheme")
	}
}
