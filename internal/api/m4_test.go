package api

import (
	"testing"
	"time"

	"github.com/ianwijma/personal-artifact/internal/db"
)

func TestStatsEndpointAndSort(t *testing.T) {
	e := newEnv(t)
	ar := targz(t, map[string]string{"index.html": helloHTML})
	for _, s := range []string{"a", "b"} {
		if code, m := e.publish(map[string]any{"slug": s}, ar); code != 201 {
			t.Fatalf("%d %v", code, m)
		}
	}
	b, _ := e.db.GetPageBySlug(t.Context(), "b")
	today := time.Now().UTC().Format("2006-01-02")
	old := time.Now().UTC().AddDate(0, 0, -40).Format("2006-01-02")
	if err := e.db.AddViews(t.Context(), []db.ViewDelta{
		{PageID: b.ID, Day: today, Views: 4, Uniques: 2, At: time.Now().Unix()},
		{PageID: b.ID, Day: old, Views: 10, Uniques: 5, At: time.Now().Unix()},
	}); err != nil {
		t.Fatal(err)
	}

	code, m := e.json("GET", "/api/v1/pages/b/stats", nil)
	days, _ := m["days"].([]any)
	if code != 200 || m["total"] != float64(14) || m["views_7d"] != float64(4) || m["views_30d"] != float64(4) || len(days) != 1 {
		t.Fatalf("stats: %d %v", code, m)
	}
	if code, m = e.json("GET", "/api/v1/pages/b/stats?days=365", nil); code != 200 || len(m["days"].([]any)) != 2 {
		t.Errorf("days=365: %d %v", code, m)
	}
	if code, _ = e.json("GET", "/api/v1/pages/b/stats?days=366", nil); code != 422 {
		t.Errorf("days=366: %d", code)
	}
	if code, _ = e.json("GET", "/api/v1/pages/nope/stats", nil); code != 404 {
		t.Errorf("missing page: %d", code)
	}

	// Page gains the view fields; list can sort by views and last viewed.
	code, m = e.json("GET", "/api/v1/pages/b", nil)
	if m["views_total"] != float64(14) || m["views_30d"] != float64(4) || m["last_viewed_at"] == nil {
		t.Errorf("page fields: %d %v", code, m)
	}
	for _, sort := range []string{"views", "viewed"} {
		_, m = e.json("GET", "/api/v1/pages?sort="+sort, nil)
		ps, _ := m["pages"].([]any)
		if len(ps) != 2 || ps[0].(map[string]any)["slug"] != "b" {
			t.Errorf("sort=%s: %v", sort, m["pages"])
		}
	}
	if code, _ = e.json("GET", "/api/v1/pages?sort=bogus", nil); code != 422 {
		t.Errorf("bad sort: %d", code)
	}

	// a is the newest page, b has the newest update.
	if _, err := e.db.ExecContext(t.Context(), `UPDATE pages SET
		created_at = created_at + (slug = 'a') * 100, updated_at = updated_at + (slug = 'b') * 200`); err != nil {
		t.Fatal(err)
	}
	for sort, first := range map[string]string{"": "b", "updated": "b", "created": "a"} {
		_, m = e.json("GET", "/api/v1/pages?sort="+sort, nil)
		ps, _ := m["pages"].([]any)
		if len(ps) != 2 || ps[0].(map[string]any)["slug"] != first {
			t.Errorf("sort=%q: want %s first: %v", sort, first, m["pages"])
		}
	}
}

func TestBrokerEventOnPublishAndRollback(t *testing.T) {
	e := newEnv(t)
	if code, m := e.publish(map[string]any{"slug": "live"}, targz(t, map[string]string{"index.html": helloHTML})); code != 201 {
		t.Fatalf("%d %v", code, m)
	}
	p, err := e.db.GetPageBySlug(t.Context(), "live")
	if err != nil {
		t.Fatal(err)
	}
	ev, cancel, ok := e.broker.Subscribe(p.ID)
	if !ok {
		t.Fatal("subscribe")
	}
	defer cancel()
	want := func(n int64) {
		t.Helper()
		select {
		case got := <-ev:
			if got != n {
				t.Errorf("event version %d, want %d", got, n)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("no event for version %d", n)
		}
	}

	if code, _ := e.publish(map[string]any{"slug": "live"}, targz(t, map[string]string{"index.html": helloHTML + "<!-- 2 -->"})); code != 201 {
		t.Fatal(code)
	}
	want(2)
	if code, m := e.json("POST", "/api/v1/pages/live/rollback", map[string]any{"to": 1}); code != 200 {
		t.Fatalf("%d %v", code, m)
	}
	want(3)
}

func TestShareLinkExpiry(t *testing.T) {
	e := newEnv(t)
	if code, m := e.publish(map[string]any{"slug": "x"}, targz(t, map[string]string{"index.html": helloHTML})); code != 201 {
		t.Fatalf("%d %v", code, m)
	}
	share := func(body map[string]any) (int, map[string]any) {
		t.Helper()
		return e.json("PUT", "/api/v1/pages/x/share", body)
	}

	code, m := share(map[string]any{"mode": "link", "expire": "7d"})
	if code != 200 || m["share_expires_at"] == nil || m["secret_url"] == nil {
		t.Fatalf("link + 7d: %d %v", code, m)
	}
	exp, secret := m["share_expires_at"], m["secret_url"]

	// Expire only applies to link mode; a past date is rejected.
	if code, m = share(map[string]any{"mode": "public", "expire": "7d"}); code != 422 || errCode(m) != "invalid_expire" {
		t.Errorf("expire on public: %d %v", code, m)
	}
	if code, m = share(map[string]any{"mode": "link", "expire": "2001-01-01T00:00:00Z"}); code != 422 {
		t.Errorf("past expiry: %d %v", code, m)
	}

	// Rotate keeps the expiry; the secret changes.
	code, m = share(map[string]any{"mode": "link", "rotate": true})
	if code != 200 || m["share_expires_at"] != exp || m["secret_url"] == secret {
		t.Errorf("rotate: %d %v", code, m)
	}
	// Extending alone keeps the secret (no epoch bump).
	secret = m["secret_url"]
	code, m = share(map[string]any{"mode": "link", "expire": "30d"})
	if code != 200 || m["share_expires_at"] == exp || m["secret_url"] != secret {
		t.Errorf("extend: %d %v", code, m)
	}
	// The Page shows it.
	if _, pm := e.json("GET", "/api/v1/pages/x", nil); pm["share_expires_at"] == nil {
		t.Errorf("page lacks share_expires_at: %v", pm)
	}
	// null clears it.
	if code, m = share(map[string]any{"mode": "link", "expire": nil}); code != 200 || m["share_expires_at"] != nil {
		t.Errorf("expire null: %d %v", code, m)
	}
	// Switching mode clears it.
	share(map[string]any{"mode": "link", "expire": "7d"})
	share(map[string]any{"mode": "private"})
	p, _ := e.db.GetPageBySlug(t.Context(), "x")
	if p.ShareExpiresAt != nil {
		t.Errorf("leaving link mode kept share_expires_at")
	}
	if code, m = share(map[string]any{"mode": "link"}); code != 200 || m["share_expires_at"] != nil {
		t.Errorf("back to link: %d %v", code, m)
	}
}
