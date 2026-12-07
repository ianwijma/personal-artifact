package api

import (
	"testing"
	"time"
)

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
