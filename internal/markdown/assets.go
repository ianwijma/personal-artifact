package markdown

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"net/http"
	"path"
	"strings"
	"time"

	chromahtml "github.com/alecthomas/chroma/v2/formatters/html"
	"github.com/alecthomas/chroma/v2/styles"
)

// AssetPrefix is the URL path under which the assets are served.
const AssetPrefix = "/_pa/assets/"

// MermaidVersion is the vendored, pinned mermaid release.
const MermaidVersion = "11.4.1"

// MermaidFile is the asset name of the vendored mermaid bundle.
const MermaidFile = "mermaid-" + MermaidVersion + ".min.js"

const (
	pageCSSFile   = "markdown.css"
	chromaCSSFile = "chroma.css"
)

//go:embed assets/markdown.css assets/mermaid-11.4.1.min.js
var assetFS embed.FS

type asset struct {
	data      []byte
	mime      string
	etag      string
	immutable bool
}

var assets = buildAssets()

func buildAssets() map[string]asset {
	m := map[string]asset{}
	add := func(name, mime string, data []byte, immutable bool) {
		sum := sha256.Sum256(data)
		m[name] = asset{data: data, mime: mime, etag: `"` + hex.EncodeToString(sum[:8]) + `"`, immutable: immutable}
	}
	css, _ := assetFS.ReadFile("assets/" + pageCSSFile)
	add(pageCSSFile, "text/css; charset=utf-8", css, false)
	js, _ := assetFS.ReadFile("assets/" + MermaidFile)
	add(MermaidFile, "text/javascript; charset=utf-8", js, true)
	add(chromaCSSFile, "text/css; charset=utf-8", chromaCSS(), false)
	return m
}

// chromaCSS builds the class-based highlight CSS: github (light) plus
// github-dark inside a prefers-color-scheme media query.
func chromaCSS() []byte {
	f := chromahtml.New(chromahtml.WithClasses(true))
	var b bytes.Buffer
	_ = f.WriteCSS(&b, styles.Get("github"))
	b.WriteString("@media (prefers-color-scheme: dark) {\n")
	_ = f.WriteCSS(&b, styles.Get("github-dark"))
	b.WriteString("}\n")
	return b.Bytes()
}

// Handler serves the markdown assets (page CSS, chroma CSS, mermaid).
// Mount it on AssetPrefix without stripping the prefix:
// mux.Handle(markdown.AssetPrefix, markdown.Handler()).
func Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		name := path.Base(strings.TrimPrefix(r.URL.Path, AssetPrefix))
		a, ok := assets[name]
		if !ok || strings.Contains(strings.TrimPrefix(r.URL.Path, AssetPrefix), "/") {
			http.NotFound(w, r)
			return
		}
		h := w.Header()
		h.Set("Content-Type", a.mime)
		h.Set("ETag", a.etag)
		h.Set("X-Content-Type-Options", "nosniff")
		if a.immutable {
			h.Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			h.Set("Cache-Control", "public, max-age=86400")
		}
		http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(a.data))
	})
}

// Asset returns the bytes of an asset by name (for tests and tooling).
func Asset(name string) ([]byte, bool) {
	a, ok := assets[name]
	return a.data, ok
}
