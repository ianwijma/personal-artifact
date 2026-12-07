// Package stats counts page views (spec section 17). Counts and unique
// visitors are kept in memory and flushed to SQLite every 60 s and on shutdown.
//
// Uniques are sha256(daily random salt + client IP + user agent) kept in memory
// per page per day. The salt is never stored, so uniques are approximate across
// restarts (a visitor seen before and after a restart counts twice that day).
package stats

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"log/slog"
	"sync"
	"time"

	"github.com/ianwijma/personal-artifact/internal/db"
)

// FlushInterval is how often Run flushes.
const FlushInterval = 60 * time.Second

type key struct {
	page int64
	day  string
}

type bucket struct {
	views   int64 // not yet flushed
	uniques int64 // new uniques not yet flushed
	last    int64 // newest hit, unix seconds
	seen    map[[16]byte]struct{}
}

// Counter is the in-memory view counter.
type Counter struct {
	db  *db.DB
	log *slog.Logger
	now func() time.Time

	mu    sync.Mutex
	b     map[key]*bucket
	salts map[string][]byte
}

// New returns a counter that flushes into d. now may be nil.
func New(d *db.DB, log *slog.Logger, now func() time.Time) *Counter {
	if now == nil {
		now = time.Now
	}
	if log == nil {
		log = slog.Default()
	}
	return &Counter{db: d, log: log, now: now, b: map[key]*bucket{}, salts: map[string][]byte{}}
}

// Day formats a time as the UTC day used in page_views_daily.
func Day(t time.Time) string { return t.UTC().Format("2006-01-02") }

// Hit counts one view of a page at time at.
func (c *Counter) Hit(pageID int64, ip, userAgent string, at time.Time) {
	day := Day(at)
	c.mu.Lock()
	defer c.mu.Unlock()
	salt, ok := c.salts[day]
	if !ok {
		salt = make([]byte, 16)
		_, _ = rand.Read(salt)
		c.salts[day] = salt
	}
	k := key{pageID, day}
	b := c.b[k]
	if b == nil {
		b = &bucket{seen: map[[16]byte]struct{}{}}
		c.b[k] = b
	}
	h := sha256.New()
	h.Write(salt)
	h.Write([]byte(ip))
	h.Write([]byte{0})
	h.Write([]byte(userAgent))
	var id [16]byte
	copy(id[:], h.Sum(nil))
	b.views++
	if at.Unix() > b.last {
		b.last = at.Unix()
	}
	if _, dup := b.seen[id]; !dup {
		b.seen[id] = struct{}{}
		b.uniques++
	}
}

// Flush writes the counts gathered since the last flush. On a database error
// the counts are kept for the next flush.
func (c *Counter) Flush(ctx context.Context) error {
	c.mu.Lock()
	var deltas []db.ViewDelta
	for k, b := range c.b {
		if b.views > 0 {
			deltas = append(deltas, db.ViewDelta{PageID: k.page, Day: k.day, Views: b.views, Uniques: b.uniques, At: b.last})
			b.views, b.uniques = 0, 0
		}
	}
	c.mu.Unlock()
	if len(deltas) == 0 {
		return nil
	}
	if err := c.db.AddViews(ctx, deltas); err != nil {
		c.mu.Lock()
		for _, v := range deltas {
			b := c.b[key{v.PageID, v.Day}]
			if b == nil {
				b = &bucket{seen: map[[16]byte]struct{}{}}
				c.b[key{v.PageID, v.Day}] = b
			}
			b.views += v.Views
			b.uniques += v.Uniques
			if v.At > b.last {
				b.last = v.At
			}
		}
		c.mu.Unlock()
		return err
	}
	c.prune()
	return nil
}

// prune drops flushed buckets and salts of days before yesterday.
func (c *Counter) prune() {
	cut := Day(c.now().AddDate(0, 0, -1))
	c.mu.Lock()
	defer c.mu.Unlock()
	for k, b := range c.b {
		if k.day < cut && b.views == 0 {
			delete(c.b, k)
		}
	}
	for d := range c.salts {
		if d < cut {
			delete(c.salts, d)
		}
	}
}

// Run flushes every FlushInterval until ctx ends. The caller flushes once more
// after the server has stopped.
func (c *Counter) Run(ctx context.Context) {
	t := time.NewTicker(FlushInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := c.Flush(ctx); err != nil && ctx.Err() == nil {
				c.log.Error("stats flush", "err", err)
			}
		}
	}
}
