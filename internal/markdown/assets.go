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

	appasset "github.com/ianwijma/personal-artifact/internal/asset"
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

// A rendered page is stored once and served for as long as it lives, so its
// HTML links the two stylesheets by their plain names. Links swaps those for
// the names that carry a hash of the content when the page is served (D40).
var (
	assets = map[string]asset{}
	links  = buildAssets()
)

func buildAssets() *strings.Replacer {
	add := func(name, mime string, data []byte, immutable bool) {
		sum := sha256.Sum256(data)
		assets[name] = asset{data: data, mime: mime, etag: `"` + hex.EncodeToString(sum[:8]) + `"`, immutable: immutable}
	}
	var swap []string
	addCSS := func(name string, data []byte) {
		hashed := appasset.Name(name, data)
		add(name, "text/css; charset=utf-8", data, false) // pages served without Links
		add(hashed, "text/css; charset=utf-8", data, true)
		swap = append(swap, `"`+AssetPrefix+name+`"`, `"`+AssetPrefix+hashed+`"`)
	}
	css, _ := assetFS.ReadFile("assets/" + pageCSSFile)
	addCSS(pageCSSFile, css)
	addCSS(chromaCSSFile, chromaCSS())
	js, _ := assetFS.ReadFile("assets/" + MermaidFile)
	add(MermaidFile, "text/javascript; charset=utf-8", js, true) // the name carries the pinned release
	return strings.NewReplacer(swap...)
}

// Links points the stylesheet links of a rendered page at the hashed names.
func Links(html []byte) []byte {
	if !bytes.Contains(html, []byte(`"`+AssetPrefix)) {
		return html
	}
	return []byte(links.Replace(string(html)))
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

// Handler serves the markdown assets (page CSS, chroma CSS, mermaid) and
// answers every other name under AssetPrefix with a 404.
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
			appasset.NotFound(w, r)
			return
		}
		h := w.Header()
		h.Set("Content-Type", a.mime)
		h.Set("ETag", a.etag)
		h.Set("X-Content-Type-Options", "nosniff")
		if a.immutable {
			h.Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			// A plain name: checked against the ETag on every use, never stale.
			h.Set("Cache-Control", "public, no-cache")
		}
		http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(a.data))
	})
}

// Asset returns the bytes of an asset by name (for tests and tooling).
func Asset(name string) ([]byte, bool) {
	a, ok := assets[name]
	return a.data, ok
}
