package stats

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/ianwijma/personal-artifact/internal/db"
)

func TestCounterFlush(t *testing.T) {
	d, err := db.Open(filepath.Join(t.TempDir(), "m.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	ctx := context.Background()
	id, err := d.CreatePage(ctx, "p", "p", nil)
	if err != nil {
		t.Fatal(err)
	}
	day1 := time.Date(2026, 6, 1, 23, 0, 0, 0, time.UTC)
	day2 := day1.Add(2 * time.Hour)
	c := New(d, nil, func() time.Time { return day2 })

	c.Hit(id, "1.1.1.1", "ua", day1)
	c.Hit(id, "1.1.1.1", "ua", day1.Add(time.Minute)) // same visitor
	c.Hit(id, "2.2.2.2", "ua", day1.Add(2*time.Minute))
	if err := c.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	c.Hit(id, "1.1.1.1", "ua", day1.Add(3*time.Minute)) // seen before the flush: not a new unique
	c.Hit(id, "1.1.1.1", "ua", day2)                    // next day: unique again
	if err := c.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if err := c.Flush(ctx); err != nil { // nothing pending
		t.Fatal(err)
	}

	rows, err := d.ViewDays(ctx, id, "2026-06-01")
	if err != nil {
		t.Fatal(err)
	}
	want := []db.DayViews{{Day: "2026-06-01", Views: 4, Uniques: 2}, {Day: "2026-06-02", Views: 1, Uniques: 1}}
	if len(rows) != 2 || rows[0] != want[0] || rows[1] != want[1] {
		t.Errorf("days = %+v, want %+v", rows, want)
	}
	p, _ := d.GetPageByID(ctx, id)
	if p.ViewsTotal != 5 || p.LastViewedAt == nil || *p.LastViewedAt != day2.Unix() {
		t.Errorf("page views_total=%d last_viewed=%v", p.ViewsTotal, p.LastViewedAt)
	}

	// Hits for a purged page are dropped, not retried forever.
	if err := d.DeletePage(ctx, id); err != nil {
		t.Fatal(err)
	}
	c.Hit(id, "9.9.9.9", "ua", day2)
	if err := c.Flush(ctx); err != nil {
		t.Errorf("flush after purge: %v", err)
	}
}
