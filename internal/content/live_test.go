package content

import (
	"bufio"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ianwijma/personal-artifact/internal/config"
	"github.com/ianwijma/personal-artifact/internal/db"
	"github.com/ianwijma/personal-artifact/internal/runtime"
)

func liveEnv(t *testing.T) (*env, db.Page, string) {
	e := newEnv(t, func(c *config.Config) {
		c.Runtime, c.LiveUpdate, c.PageTokenTTL = true, true, time.Hour
	})
	e.srv.deps.Broker = runtime.NewBroker()
	e.srv.heartbeat = 30 * time.Millisecond
	p := e.seed("pub", db.SharePublic, map[string]string{"index.html": "<head></head>"})
	m := tokRe.FindStringSubmatch(e.get("/embed/pub/").Body.String())
	if m == nil {
		t.Fatal("no token")
	}
	return e, p, m[1]
}

func TestLiveStream(t *testing.T) {
	e, p, tok := liveEnv(t)
	ts := httptest.NewServer(e.h)
	defer ts.Close()

	// Bad or missing token, wrong page: 401.
	pathTok := e.mint(p, runtime.ViaOwner) // a path token is no page token
	for _, u := range []string{"/_pa/live/pub", "/_pa/live/pub?t=junk", "/_pa/live/other?t=" + tok, "/_pa/live/pub?t=" + pathTok} {
		resp, err := http.Get(ts.URL + u)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != 401 {
			t.Errorf("%s: %d", u, resp.StatusCode)
		}
	}

	// Preflight: 204 with CORS.
	req, _ := http.NewRequest("OPTIONS", ts.URL+"/_pa/live/pub", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 204 || resp.Header.Get("Access-Control-Allow-Origin") != "*" {
		t.Errorf("preflight: %d %v", resp.StatusCode, resp.Header)
	}

	resp, err = http.Get(ts.URL + "/_pa/live/pub?t=" + tok)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "text/event-stream" ||
		resp.Header.Get("Access-Control-Allow-Origin") != "*" {
		t.Fatalf("stream: %d %v", resp.StatusCode, resp.Header)
	}
	lines := make(chan string, 32)
	go func() {
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() {
			lines <- sc.Text()
		}
		close(lines)
	}()
	next := func(prefix string) {
		t.Helper()
		timeout := time.After(3 * time.Second)
		for {
			select {
			case l := <-lines:
				if strings.HasPrefix(l, prefix) {
					return
				}
			case <-timeout:
				t.Fatalf("no line starting %q", prefix)
			}
		}
	}
	next(": ping") // heartbeat
	e.srv.deps.Broker.Emit(p.ID, 2)
	next("event: version")
	next("data: 2")
}

// A new connection starts with the current version, so a client that missed
// events while its tab was frozen can catch up by reconnecting.
func TestLiveStreamSendsCurrentVersion(t *testing.T) {
	e, p, tok := liveEnv(t)
	ts := httptest.NewServer(e.h)
	defer ts.Close()
	resp, err := http.Get(ts.URL + "/_pa/live/pub?t=" + tok)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	cur, err := e.srv.deps.DB.GetPageByID(t.Context(), p.ID)
	if err != nil || cur.CurrentVersion < 1 {
		t.Fatalf("page: %v %d", err, cur.CurrentVersion)
	}
	// Read in a goroutine and bound the wait, so a missing first event fails
	// in seconds instead of reading heartbeats until the go test timeout.
	lines := make(chan string, 32)
	go func() {
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() {
			lines <- sc.Text()
		}
		close(lines)
	}()
	var got []string
	timeout := time.After(3 * time.Second)
	for len(got) < 2 {
		select {
		case l, ok := <-lines:
			if !ok {
				t.Fatalf("stream ended, got %v", got)
			}
			if strings.HasPrefix(l, "event:") || strings.HasPrefix(l, "data:") {
				got = append(got, l)
			}
		case <-timeout:
			t.Fatalf("no first version event within 3s, got %v", got)
		}
	}
	want := "data: " + strconv.FormatInt(cur.CurrentVersion, 10)
	if len(got) != 2 || got[0] != "event: version" || got[1] != want {
		t.Errorf("first event: %v, want version %s", got, want)
	}
}

func TestLiveStreamClosesWhenTokenDies(t *testing.T) {
	e, p, tok := liveEnv(t)
	ts := httptest.NewServer(e.h)
	defer ts.Close()
	resp, err := http.Get(ts.URL + "/_pa/live/pub?t=" + tok)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	e.setMode(p.ID, db.ShareLink, "")
	done := make(chan struct{})
	go func() {
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() {
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("stream still open after epoch bump")
	}
}

func TestLiveStreamLimitAndOff(t *testing.T) {
	e, p, tok := liveEnv(t)
	for i := 0; i < runtime.MaxStreams; i++ {
		if _, _, ok := e.srv.deps.Broker.Subscribe(p.ID); !ok {
			t.Fatal("subscribe")
		}
	}
	if rec := e.get("/_pa/live/pub?t=" + tok); rec.Code != 503 {
		t.Errorf("stream above the cap: %d", rec.Code)
	}

	e.srv.deps.Config.LiveUpdate = false
	if rec := e.get("/_pa/live/pub?t=" + tok); rec.Code != 404 {
		t.Errorf("live update off: %d", rec.Code)
	}
}
