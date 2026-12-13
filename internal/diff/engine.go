package diff

import (
	"container/list"
	"context"
	"io"
	"sort"
	"strings"
	"sync"

	_ "embed"

	"github.com/ianwijma/personal-artifact/internal/asset"
	"github.com/ianwijma/personal-artifact/internal/blob"
	"github.com/ianwijma/personal-artifact/internal/db"
)

//go:embed diff.css
var cssData []byte

//go:embed diff.js
var jsData []byte

// Asset paths. The names carry a hash of the file's content (D40).
var (
	CSSPath = "/_pa/assets/" + asset.Name("diff.css", cssData)
	JSPath  = "/_pa/assets/" + asset.Name("diff.js", jsData)
)

// CSS and JS return the embedded compare view assets.
func CSS() []byte { return cssData }
func JS() []byte  { return jsData }

// File statuses of a compare summary.
const (
	StatusAdded   = "added"
	StatusRemoved = "removed"
	StatusChanged = "changed"
	StatusSame    = "same"
)

// FileDiff is one row of the file list.
type FileDiff struct {
	Path         string `json:"path"`
	Status       string `json:"status"`
	AddedWords   int    `json:"added_words"`
	RemovedWords int    `json:"removed_words"`
	Layout       bool   `json:"layout_changed,omitempty"`
	TooLarge     bool   `json:"too_large,omitempty"`
}

// Summary is the compare result of two versions.
type Summary struct {
	AddedWords   int        `json:"added_words"`
	RemovedWords int        `json:"removed_words"`
	Files        []FileDiff `json:"files"`
}

// Engine compares versions and caches the marked HTML in memory. Versions are
// immutable, so entries are keyed by the content hashes of the two files.
type Engine struct {
	DB       *db.DB
	Blob     blob.Store
	MaxBytes int // HTML larger than this is not compared (0 = no limit)

	mu    sync.Mutex
	order *list.List // front = most recent
	items map[string]*list.Element
}

// cacheSize: an entry can hold a marked file of up to MaxBytes (5 MB default).
const cacheSize = 16

type entry struct {
	key string
	res Result
}

func (e *Engine) get(key string) (Result, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if el, ok := e.items[key]; ok {
		e.order.MoveToFront(el)
		return el.Value.(*entry).res, true
	}
	return Result{}, false
}

func (e *Engine) put(key string, r Result) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.items == nil {
		e.items, e.order = map[string]*list.Element{}, list.New()
	}
	if el, ok := e.items[key]; ok {
		el.Value.(*entry).res = r
		e.order.MoveToFront(el)
		return
	}
	e.items[key] = e.order.PushFront(&entry{key, r})
	for e.order.Len() > cacheSize {
		el := e.order.Back()
		e.order.Remove(el)
		delete(e.items, el.Value.(*entry).key)
	}
}

func (e *Engine) read(ctx context.Context, sha string) ([]byte, error) {
	if sha == "" {
		return nil, nil
	}
	rc, _, err := e.Blob.Open(ctx, blob.BlobKey(sha))
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	return io.ReadAll(rc)
}

func isHTML(f db.VersionFile) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(f.ContentType)), "text/html")
}

// Marked returns b's file with the changes since a marked. fa is the same
// path in version a (zero value when it does not exist there).
func (e *Engine) Marked(ctx context.Context, fa, fb db.VersionFile) (Result, error) {
	key := fa.BlobSHA256 + "~" + fb.BlobSHA256 + "~" + fb.Path
	if r, ok := e.get(key); ok {
		return r, nil
	}
	if e.MaxBytes > 0 && (fa.Size > int64(e.MaxBytes) || fb.Size > int64(e.MaxBytes)) {
		return Result{TooLarge: true}, nil // not cached: nothing was read
	}
	bb, err := e.read(ctx, fb.BlobSHA256)
	if err != nil {
		return Result{}, err
	}
	ab, err := e.read(ctx, fa.BlobSHA256)
	if err != nil {
		return Result{}, err
	}
	r := Compare(ab, bb, e.MaxBytes)
	e.put(key, r)
	return r, nil
}

// Summarize lists the files of both versions with their status and word counts.
func (e *Engine) Summarize(ctx context.Context, a, b db.Version) (Summary, error) {
	fa, err := e.DB.ListVersionFiles(ctx, a.ID)
	if err != nil {
		return Summary{}, err
	}
	fb, err := e.DB.ListVersionFiles(ctx, b.ID)
	if err != nil {
		return Summary{}, err
	}
	am := map[string]db.VersionFile{}
	for _, f := range fa {
		am[f.Path] = f
	}
	bm := map[string]db.VersionFile{}
	paths := []string{}
	for _, f := range fb {
		bm[f.Path] = f
		paths = append(paths, f.Path)
	}
	for _, f := range fa {
		if _, ok := bm[f.Path]; !ok {
			paths = append(paths, f.Path)
		}
	}
	sort.Strings(paths)
	var s Summary
	s.Files = []FileDiff{}
	for _, p := range paths {
		x, inA := am[p]
		y, inB := bm[p]
		d := FileDiff{Path: p}
		switch {
		case !inB:
			d.Status = StatusRemoved
		case !inA:
			d.Status = StatusAdded
		case x.BlobSHA256 == y.BlobSHA256:
			d.Status = StatusSame
		default:
			d.Status = StatusChanged
		}
		if inB && inA && d.Status == StatusChanged && isHTML(x) && isHTML(y) {
			r, err := e.Marked(ctx, x, y)
			if err != nil {
				return Summary{}, err
			}
			d.AddedWords, d.RemovedWords, d.Layout, d.TooLarge = r.Added, r.Removed, r.LayoutChanged, r.TooLarge
		}
		s.AddedWords += d.AddedWords
		s.RemovedWords += d.RemovedWords
		s.Files = append(s.Files, d)
	}
	return s, nil
}
