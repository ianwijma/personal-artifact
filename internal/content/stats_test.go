package content

import (
	"context"
	"testing"
	"time"

	"github.com/ianwijma/personal-artifact/internal/config"
	"github.com/ianwijma/personal-artifact/internal/db"
	"github.com/ianwijma/personal-artifact/internal/stats"
)

func TestViewCounting(t *testing.T) {
	e := newEnv(t, func(c *config.Config) { c.Runtime = true })
	counter := stats.New(e.db, nil, func() time.Time { return e.now })
	e.srv.deps.Stats = counter
	p := e.seed("pub", db.SharePublic, map[string]string{
		"index.html": "<head></head>", "app.js": "var a=1;",
	})

	e.get("/embed/pub/")             // counts
	e.get("/embed/pub/", e.owner)    // owner visits count (D25)
	e.get("/embed/pub/app.js")       // asset: no
	e.do("HEAD", "/embed/pub/")      // HEAD: no
	e.get("/embed/pub/missing.html") // 404: no
	e.get("/embed/pub@1/")           // version path HTML counts
	if err := counter.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	got, _ := e.db.GetPageByID(context.Background(), p.ID)
	if got.ViewsTotal != 3 {
		t.Errorf("views_total = %d, want 3", got.ViewsTotal)
	}
}
