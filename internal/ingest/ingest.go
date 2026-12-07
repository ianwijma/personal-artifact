// Package ingest unpacks, validates and stores uploaded page archives
// (spec section 5).
package ingest

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"html"
	"io"
	"path"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/ianwijma/personal-artifact/internal/blob"
	"github.com/ianwijma/personal-artifact/internal/markdown"
)

// Kinds and roles, matching the versions / version_files columns.
const (
	KindHTML     = "html"
	KindMarkdown = "markdown"
	KindSite     = "site"

	RoleSource   = "source"
	RoleRendered = "rendered"
)

const (
	defaultMaxBytes = 50 << 20
	defaultMaxFiles = 2000
	maxPathBytes    = 255
	maxTitleRunes   = 200
)

// Options configure Process / Prepare. Zero values use the defaults.
type Options struct {
	MaxBytes int64  // PA_MAX_UPLOAD_MB in bytes; caps compressed and unpacked size (default 50 MB)
	MaxFiles int    // PA_MAX_FILES (default 2000)
	Slug     string // fallback title when none is found
}

// File is one file of the version.
type File struct {
	Path        string
	SHA256      string
	Size        int64
	ContentType string
	Role        string // RoleSource or RoleRendered
	Data        []byte `json:"-"` // content; dropped by Process after the blob is written
}

// Result describes the validated archive.
type Result struct {
	Kind         string
	Entry        string
	Title        string
	Tags         []string // from the entry's Markdown front matter, if any
	Files        []File   // sorted by path
	ManifestHash string
	TotalSize    int64
	Warnings     []string
}

// Process validates the archive, renders Markdown, and writes every blob to
// store (content-addressed, skipped if already present). The caller records
// blobs, version and files in the DB. Errors of type *Error map to API codes;
// any other error is an internal failure.
func Process(ctx context.Context, store blob.Store, r io.Reader, opts Options) (*Result, error) {
	res, err := Prepare(r, opts)
	if err != nil {
		return nil, err
	}
	done := map[string]bool{}
	for i := range res.Files {
		f := &res.Files[i]
		if !done[f.SHA256] {
			key := blob.BlobKey(f.SHA256)
			ok, err := store.Exists(ctx, key)
			if err != nil {
				return nil, fmt.Errorf("ingest: check blob: %w", err)
			}
			if !ok {
				if err := store.Put(ctx, key, bytes.NewReader(f.Data), f.Size, "application/octet-stream"); err != nil {
					return nil, fmt.Errorf("ingest: write blob: %w", err)
				}
			}
			done[f.SHA256] = true
		}
		f.Data = nil
	}
	return res, nil
}

var errLimit = errors.New("upload limit exceeded")

type limitReader struct {
	r io.Reader
	n int64
}

func (l *limitReader) Read(p []byte) (int, error) {
	if l.n <= 0 {
		return 0, errLimit
	}
	if int64(len(p)) > l.n {
		p = p[:l.n]
	}
	n, err := l.r.Read(p)
	l.n -= int64(n)
	return n, err
}

// Prepare does everything except writing blobs. File.Data is filled.
func Prepare(r io.Reader, opts Options) (*Result, error) {
	if opts.MaxBytes <= 0 {
		opts.MaxBytes = defaultMaxBytes
	}
	if opts.MaxFiles <= 0 {
		opts.MaxFiles = defaultMaxFiles
	}
	orig, err := unpack(r, opts)
	if err != nil {
		return nil, err
	}
	return build(orig, opts)
}

type rawFile struct {
	path string
	data []byte
}

func readErr(err error) error {
	if errors.Is(err, errLimit) {
		return tooLarge("archive exceeds the upload size limit")
	}
	return invalid("not a valid tar.gz archive: " + err.Error())
}

func unpack(r io.Reader, opts Options) ([]rawFile, error) {
	// +1 so an archive of exactly MaxBytes passes but reading beyond fails.
	gz, err := gzip.NewReader(&limitReader{r: r, n: opts.MaxBytes + 1})
	if err != nil {
		return nil, readErr(err)
	}
	tr := tar.NewReader(gz)
	seen := map[string]bool{}
	var files []rawFile
	var total int64
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, readErr(err)
		}
		switch hdr.Typeflag {
		case tar.TypeXGlobalHeader:
			continue
		case tar.TypeDir:
			if strings.HasPrefix(hdr.Name, "/") {
				return nil, invalid(fmt.Sprintf("absolute path %q", hdr.Name))
			}
			if n := strings.TrimSuffix(strings.TrimPrefix(hdr.Name, "./"), "/"); n == "" || n == "." {
				continue // the archive root itself
			}
			if _, err := cleanPath(hdr.Name); err != nil {
				return nil, err
			}
			continue
		case tar.TypeReg:
		default:
			return nil, invalid(fmt.Sprintf("entry %q: only regular files and directories are allowed", hdr.Name))
		}
		p, err := cleanPath(hdr.Name)
		if err != nil {
			return nil, err
		}
		if seen[p] {
			return nil, invalid(fmt.Sprintf("duplicate path %q", p))
		}
		seen[p] = true
		if len(files)+1 > opts.MaxFiles {
			return nil, invalid(fmt.Sprintf("too many files (max %d)", opts.MaxFiles))
		}
		if hdr.Size < 0 || hdr.Size > opts.MaxBytes-total {
			return nil, tooLarge("archive exceeds the upload size limit")
		}
		data, err := io.ReadAll(io.LimitReader(tr, hdr.Size))
		if err != nil {
			return nil, readErr(err)
		}
		total += int64(len(data))
		files = append(files, rawFile{p, data})
	}
	// Read to the end of the gzip stream: verifies the checksum and applies the size limit.
	if _, err := io.Copy(io.Discard, gz); err != nil {
		return nil, readErr(err)
	}
	if len(files) == 0 {
		return nil, invalid("archive contains no files")
	}
	// A path cannot be both a file and a directory.
	for p := range seen {
		for d := path.Dir(p); d != "."; d = path.Dir(d) {
			if seen[d] {
				return nil, invalid(fmt.Sprintf("%q is both a file and a directory", d))
			}
		}
	}
	return files, nil
}

// cleanPath validates a tar entry name and returns the normalised relative path.
func cleanPath(name string) (string, error) {
	if !utf8.ValidString(name) {
		return "", invalid("path is not valid UTF-8")
	}
	if strings.HasPrefix(name, "/") {
		return "", invalid(fmt.Sprintf("absolute path %q", name))
	}
	for strings.HasPrefix(name, "./") {
		name = name[2:]
	}
	name = strings.TrimSuffix(name, "/")
	if name == "" || name == "." {
		return "", invalid("empty path")
	}
	if len(name) > maxPathBytes {
		return "", invalid(fmt.Sprintf("path longer than %d bytes", maxPathBytes))
	}
	for _, c := range name {
		if c < 0x20 || c == 0x7f || c == '\\' {
			return "", invalid(fmt.Sprintf("invalid character in path %q", name))
		}
	}
	for _, part := range strings.Split(name, "/") {
		if part == "" || part == "." || part == ".." {
			return "", invalid(fmt.Sprintf("invalid path %q", name))
		}
	}
	return name, nil
}

func ext(p string) string { return strings.ToLower(path.Ext(p)) }

func isHTML(p string) bool { e := ext(p); return e == ".html" || e == ".htm" }
func isMD(p string) bool   { return ext(p) == ".md" }

var (
	titleRe = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)
	absRe   = regexp.MustCompile(`(?i)\b(?:src|href)\s*=\s*["']/[^/"']`)
)

func build(orig []rawFile, opts Options) (*Result, error) {
	res := &Result{}
	have := map[string]bool{}
	origHas := map[string]bool{}
	var htmlFiles, mdFiles []string
	for _, f := range orig {
		have[f.path] = true
		origHas[f.path] = true
		switch {
		case isHTML(f.path):
			htmlFiles = append(htmlFiles, f.path)
		case isMD(f.path):
			mdFiles = append(mdFiles, f.path)
		}
	}

	switch {
	case len(orig) == 1 && len(mdFiles) == 1:
		res.Kind = KindMarkdown
	case len(orig) == 1 && len(htmlFiles) == 1:
		res.Kind = KindHTML
	default:
		res.Kind = KindSite
	}

	rendered := map[string]*markdown.Result{} // keyed by rendered html path
	var files []File
	for _, f := range orig {
		files = append(files, newFile(f.path, f.data, RoleSource))
		if isHTML(f.path) && absRe.Match(f.data) {
			res.Warnings = append(res.Warnings, fmt.Sprintf(
				"%s uses root-absolute URLs (src=\"/...\" or href=\"/...\"); pages live under /embed/<id>/, so only relative paths work", f.path))
		}
	}
	for _, f := range orig {
		if !isMD(f.path) {
			continue
		}
		target := strings.TrimSuffix(f.path, path.Ext(f.path)) + ".html"
		if have[target] {
			continue
		}
		mr, err := markdown.Render(f.data)
		if err != nil {
			return nil, fmt.Errorf("ingest: render %s: %w", f.path, err)
		}
		rendered[target] = mr
		have[target] = true
		files = append(files, newFile(target, mr.HTML, RoleRendered))
	}

	// Entry.
	switch {
	case origHas["index.html"]:
		res.Entry = "index.html"
	case len(htmlFiles) == 1:
		res.Entry = htmlFiles[0]
	case rendered["index.html"] != nil:
		res.Entry = "index.html"
	case res.Kind == KindMarkdown:
		// A single Markdown file is its own entry.
		for p := range rendered {
			res.Entry = p
		}
	default:
		return nil, invalid("no entry page: add index.html (or index.md)")
	}

	// Title and tags.
	if mr := rendered[res.Entry]; mr != nil {
		res.Title, res.Tags = mr.Title, mr.Tags
	} else {
		for _, f := range files {
			if f.Path == res.Entry {
				if m := titleRe.FindSubmatch(f.Data); m != nil {
					res.Title = cleanTitle(string(m[1]))
				}
			}
		}
	}
	if res.Title == "" {
		res.Title = opts.Slug
	}

	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	h := sha256.New()
	for _, f := range files {
		fmt.Fprintf(h, "%s\x00%s\n", f.Path, f.SHA256)
		res.TotalSize += f.Size
	}
	res.ManifestHash = hex.EncodeToString(h.Sum(nil))
	res.Files = files
	return res, nil
}

func newFile(p string, data []byte, role string) File {
	sum := sha256.Sum256(data)
	return File{
		Path:        p,
		SHA256:      hex.EncodeToString(sum[:]),
		Size:        int64(len(data)),
		ContentType: ContentType(p),
		Role:        role,
		Data:        data,
	}
}

func cleanTitle(s string) string {
	s = strings.Join(strings.Fields(html.UnescapeString(s)), " ")
	if r := []rune(s); len(r) > maxTitleRunes {
		s = string(r[:maxTitleRunes])
	}
	return s
}
