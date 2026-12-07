package ingest

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/ianwijma/personal-artifact/internal/blob"
)

type ent struct {
	name string
	body string
	typ  byte
	link string
}

func mkTar(t *testing.T, ents ...ent) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, e := range ents {
		typ := e.typ
		if typ == 0 {
			typ = tar.TypeReg
		}
		h := &tar.Header{Name: e.name, Typeflag: typ, Mode: 0o644, Linkname: e.link}
		if typ == tar.TypeReg {
			h.Size = int64(len(e.body))
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if typ == tar.TypeReg {
			tw.Write([]byte(e.body))
		}
	}
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

func prep(t *testing.T, opts Options, ents ...ent) (*Result, error) {
	return Prepare(bytes.NewReader(mkTar(t, ents...)), opts)
}

func wantCode(t *testing.T, err error, code string) {
	t.Helper()
	var ie *Error
	if !errors.As(err, &ie) || ie.Code != code {
		t.Fatalf("want %s, got %v", code, err)
	}
}

func TestMaliciousArchives(t *testing.T) {
	ok := ent{name: "index.html", body: "<p>x</p>"}
	cases := map[string][]ent{
		"dotdot":        {ok, {name: "../evil.txt", body: "x"}},
		"dotdot-nested": {ok, {name: "a/../../evil.txt", body: "x"}},
		"absolute":      {ok, {name: "/etc/passwd", body: "x"}},
		"symlink":       {ok, {name: "l", typ: tar.TypeSymlink, link: "/etc/passwd"}},
		"hardlink":      {ok, {name: "l", typ: tar.TypeLink, link: "index.html"}},
		"device":        {ok, {name: "dev", typ: tar.TypeChar}},
		"fifo":          {ok, {name: "f", typ: tar.TypeFifo}},
		"long-path":     {ok, {name: strings.Repeat("a", 256), body: "x"}},
		"bad-utf8":      {ok, {name: "a\xff.txt", body: "x"}},
		"duplicate":     {ok, {name: "index.html", body: "y"}},
		"dup-dotslash":  {ok, {name: "./index.html", body: "y"}},
		"file-and-dir":  {ok, {name: "a", body: "x"}, {name: "a/b", body: "y"}},
		"backslash":     {ok, {name: `a\b.txt`, body: "x"}},
		"abs-dir":       {ok, {name: "/tmp/", typ: tar.TypeDir}},
		"dotdot-dir":    {ok, {name: "../d/", typ: tar.TypeDir}},
		"empty":         {},
	}
	for name, ents := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := prep(t, Options{}, ents...)
			wantCode(t, err, CodeInvalidArchive)
		})
	}
}

func TestNotGzip(t *testing.T) {
	_, err := Prepare(strings.NewReader("hello"), Options{})
	wantCode(t, err, CodeInvalidArchive)
}

func TestLimits(t *testing.T) {
	_, err := prep(t, Options{MaxFiles: 2},
		ent{name: "index.html", body: "a"}, ent{name: "b", body: "b"}, ent{name: "c", body: "c"})
	wantCode(t, err, CodeInvalidArchive)

	// Unpacked size over the limit (highly compressible).
	_, err = prep(t, Options{MaxBytes: 1000}, ent{name: "index.html", body: strings.Repeat("a", 5000)})
	wantCode(t, err, CodeTooLarge)

	// Compressed upload over the limit.
	data := mkTar(t, ent{name: "index.html", body: "<p>x</p>"})
	_, err = Prepare(bytes.NewReader(data), Options{MaxBytes: int64(len(data)) - 5})
	wantCode(t, err, CodeTooLarge)

	if (&Error{Code: CodeTooLarge}).Status() != 413 || (&Error{Code: CodeInvalidArchive}).Status() != 422 {
		t.Fatal("status mapping")
	}
}

func TestKindEntryTitle(t *testing.T) {
	r, err := prep(t, Options{Slug: "my-slug"}, ent{name: "page.html", body: "<html><head><title> Hi &amp;\n there </title></head></html>"})
	if err != nil || r.Kind != KindHTML || r.Entry != "page.html" || r.Title != "Hi & there" {
		t.Fatalf("%+v %v", r, err)
	}

	r, err = prep(t, Options{Slug: "my-slug"}, ent{name: "./a.html", body: "<p>no title</p>"})
	if err != nil || r.Title != "my-slug" {
		t.Fatalf("%+v %v", r, err)
	}

	r, err = prep(t, Options{}, ent{name: "notes.md", body: "---\ntitle: T\ntags: [x]\n---\n# H\n"})
	if err != nil || r.Kind != KindMarkdown || r.Entry != "notes.html" || r.Title != "T" || len(r.Tags) != 1 {
		t.Fatalf("%+v %v", r, err)
	}
	// sorted: notes.html (rendered) < notes.md (source)
	if len(r.Files) != 2 || r.Files[0].Role != RoleRendered || r.Files[1].Role != RoleSource {
		t.Fatalf("roles: %+v", r.Files)
	}

	r, err = prep(t, Options{}, ent{name: "./", typ: tar.TypeDir}, ent{name: "index.md", body: "# Home\n"}, ent{name: "img/a.png", body: "x"})
	if err != nil || r.Kind != KindSite || r.Entry != "index.html" || r.Title != "Home" {
		t.Fatalf("%+v %v", r, err)
	}

	// index.html wins; existing x.html is not overwritten by x.md.
	r, err = prep(t, Options{}, ent{name: "index.html", body: "<title>A</title>"}, ent{name: "index.md", body: "# B"}, ent{name: "z.html", body: "z"})
	if err != nil || r.Entry != "index.html" || r.Title != "A" || len(r.Files) != 3 {
		t.Fatalf("%+v %v", r, err)
	}

	// No entry.
	_, err = prep(t, Options{}, ent{name: "a.html", body: "a"}, ent{name: "b.html", body: "b"})
	wantCode(t, err, CodeInvalidArchive)
	_, err = prep(t, Options{}, ent{name: "a.css", body: "a"})
	wantCode(t, err, CodeInvalidArchive)
}

func TestContentTypeAndManifest(t *testing.T) {
	if ContentType("a/B.PNG") != "image/png" || ContentType("x.unknown") != "application/octet-stream" {
		t.Fatal("content types")
	}
	r1, _ := prep(t, Options{}, ent{name: "index.html", body: "a"}, ent{name: "s.css", body: "b"})
	r2, _ := prep(t, Options{}, ent{name: "s.css", body: "b"}, ent{name: "index.html", body: "a"})
	r3, _ := prep(t, Options{}, ent{name: "index.html", body: "a"}, ent{name: "s.css", body: "c"})
	if r1.ManifestHash != r2.ManifestHash || r1.ManifestHash == r3.ManifestHash {
		t.Fatal("manifest hash must be order independent and content dependent")
	}
	if r1.TotalSize != 2 || r1.Files[1].ContentType != "text/css; charset=utf-8" {
		t.Fatalf("%+v", r1)
	}
}

func TestAbsoluteURLWarning(t *testing.T) {
	r, _ := prep(t, Options{}, ent{name: "index.html", body: `<img src="/logo.png"><a href="//cdn.x/y">`})
	if len(r.Warnings) != 1 || !strings.Contains(r.Warnings[0], "index.html") {
		t.Fatalf("%v", r.Warnings)
	}
	r, _ = prep(t, Options{}, ent{name: "index.html", body: `<img src="logo.png"><a href="//cdn.x/y"><a href="https://x/">`})
	if len(r.Warnings) != 0 {
		t.Fatalf("%v", r.Warnings)
	}
	// Rendered Markdown pages use /_pa/assets/ on purpose: no warning.
	r, _ = prep(t, Options{}, ent{name: "a.md", body: "# a"})
	if len(r.Warnings) != 0 {
		t.Fatalf("%v", r.Warnings)
	}
}

func TestProcessWritesBlobs(t *testing.T) {
	store := blob.NewMem()
	data := mkTar(t, ent{name: "index.html", body: "<p>x</p>"}, ent{name: "copy.txt", body: "<p>x</p>"})
	r, err := Process(context.Background(), store, bytes.NewReader(data), Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range r.Files {
		if f.Data != nil {
			t.Fatal("data should be dropped")
		}
		rc, _, err := store.Open(context.Background(), blob.BlobKey(f.SHA256))
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(rc)
		rc.Close()
		if string(b) != "<p>x</p>" {
			t.Fatalf("blob %q", b)
		}
	}
	// Re-processing the same archive is fine (blobs exist).
	if _, err := Process(context.Background(), store, bytes.NewReader(data), Options{}); err != nil {
		t.Fatal(err)
	}
	// Invalid archives write nothing.
	store2 := blob.NewMem()
	bad := mkTar(t, ent{name: "index.html", body: "ok"}, ent{name: "../x", body: "bad"})
	if _, err := Process(context.Background(), store2, bytes.NewReader(bad), Options{}); err == nil {
		t.Fatal("expected error")
	}
	n := 0
	store2.List(context.Background(), "", func(string) error { n++; return nil })
	if n != 0 {
		t.Fatalf("%d blobs written for invalid archive", n)
	}
}
