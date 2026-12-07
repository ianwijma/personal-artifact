// Package blob is the object storage layer (spec section 6): one Store
// interface over gocloud.dev/blob for file, s3 and mem drivers.
package blob

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"time"

	"gocloud.dev/blob"
	_ "gocloud.dev/blob/fileblob"
	_ "gocloud.dev/blob/memblob"
	_ "gocloud.dev/blob/s3blob"
	"gocloud.dev/gcerrors"
)

// Attrs describes a stored object.
type Attrs struct {
	Size    int64
	ModTime time.Time
}

// Store is the storage interface used by the rest of the server.
type Store interface {
	Put(ctx context.Context, key string, r io.Reader, size int64, contentType string) error
	// Open returns a seekable reader (usable with http.ServeContent) and attrs.
	Open(ctx context.Context, key string) (io.ReadSeekCloser, Attrs, error)
	Exists(ctx context.Context, key string) (bool, error)
	Delete(ctx context.Context, key string) error
	// List calls fn for every key with the given prefix (recursive).
	List(ctx context.Context, prefix string, fn func(key string) error) error
	Ping(ctx context.Context) error
}

// BlobKey returns the storage key of a content blob: blobs/sha256/<aa>/<hash>.
// hash is the lowercase hex sha256 (at least 2 chars).
func BlobKey(sha256hex string) string {
	return "blobs/sha256/" + sha256hex[:2] + "/" + sha256hex
}

// BackupKey returns the key of a metadata backup made at t (UTC).
func BackupKey(t time.Time) string {
	return "backups/meta-" + t.UTC().Format("20060102T150405") + ".sqlite"
}

// BackupPrefix is the key prefix under which backups are stored.
const BackupPrefix = "backups/"

// IsNotFound reports whether err means the key does not exist.
func IsNotFound(err error) bool {
	return errors.Is(err, ErrNotFound) || blobNotFound(err)
}

func blobNotFound(err error) bool {
	return err != nil && gcerrors.Code(err) == gcerrors.NotFound
}

// ErrNotFound is returned by Open when the key does not exist.
var ErrNotFound = fmt.Errorf("blob: not found")

type store struct {
	b *blob.Bucket
}

// Open opens the store at a gocloud URL: file:///dir, s3://bucket?..., mem://.
// For file URLs the directory is created on demand and no .attrs sidecar
// files are written (content types live in the database).
func Open(ctx context.Context, rawURL string) (Store, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, fmt.Errorf("blob: bad storage url: %w", err)
	}
	if u.Scheme == "file" {
		q := u.Query()
		if q.Get("metadata") == "" {
			q.Set("metadata", "skip")
		}
		if q.Get("create_dir") == "" {
			q.Set("create_dir", "true")
		}
		// Temp files next to the target: os.TempDir is often another
		// filesystem (container /tmp vs PVC), and rename across devices fails.
		if q.Get("no_tmp_dir") == "" {
			q.Set("no_tmp_dir", "true")
		}
		u.RawQuery = q.Encode()
	}
	b, err := blob.OpenBucket(ctx, u.String())
	if err != nil {
		return nil, fmt.Errorf("blob: open %s: %w", u.Scheme, err)
	}
	return &store{b: b}, nil
}

// NewMem returns an in-memory store for tests.
func NewMem() Store {
	b, err := blob.OpenBucket(context.Background(), "mem://")
	if err != nil {
		panic(err)
	}
	return &store{b: b}
}

func (s *store) Put(ctx context.Context, key string, r io.Reader, size int64, contentType string) error {
	// Cancelling the writer context aborts the write, so a partial object is never committed.
	wctx, cancel := context.WithCancel(ctx)
	defer cancel()
	w, err := s.b.NewWriter(wctx, key, &blob.WriterOptions{ContentType: contentType})
	if err != nil {
		return err
	}
	if _, err := io.Copy(w, r); err != nil {
		cancel()
		w.Close()
		return err
	}
	return w.Close()
}

func (s *store) Open(ctx context.Context, key string) (io.ReadSeekCloser, Attrs, error) {
	r, err := s.b.NewReader(ctx, key, nil)
	if err != nil {
		if blobNotFound(err) {
			return nil, Attrs{}, ErrNotFound
		}
		return nil, Attrs{}, err
	}
	return r, Attrs{Size: r.Size(), ModTime: r.ModTime()}, nil
}

func (s *store) Exists(ctx context.Context, key string) (bool, error) {
	return s.b.Exists(ctx, key)
}

func (s *store) Delete(ctx context.Context, key string) error {
	err := s.b.Delete(ctx, key)
	if blobNotFound(err) {
		return nil
	}
	return err
}

func (s *store) List(ctx context.Context, prefix string, fn func(key string) error) error {
	it := s.b.List(&blob.ListOptions{Prefix: prefix})
	for {
		obj, err := it.Next(ctx)
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		if obj.IsDir {
			continue
		}
		if err := fn(obj.Key); err != nil {
			return err
		}
	}
}

func (s *store) Ping(ctx context.Context) error {
	ok, err := s.b.IsAccessible(ctx)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("blob: storage not accessible")
	}
	return nil
}
