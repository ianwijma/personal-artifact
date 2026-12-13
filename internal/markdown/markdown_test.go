package markdown

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestGolden(t *testing.T) {
	files, err := filepath.Glob("testdata/*.md")
	if err != nil || len(files) == 0 {
		t.Fatalf("no testdata: %v", err)
	}
	for _, f := range files {
		name := strings.TrimSuffix(filepath.Base(f), ".md")
		t.Run(name, func(t *testing.T) {
			src, _ := os.ReadFile(f)
			res, err := Render(src)
			if err != nil {
				t.Fatal(err)
			}
			golden := filepath.Join("testdata", name+".golden")
			want, err := os.ReadFile(golden)
			if err != nil || string(want) != string(res.HTML) {
				// Leave the actual output next to the golden file for review.
				_ = os.WriteFile(filepath.Join("testdata", name+".got"), res.HTML, 0o644)
				t.Fatalf("output differs from %s (actual in testdata/%s.got): read err %v", golden, name, err)
			}
		})
	}
}

func TestMeta(t *testing.T) {
	src, _ := os.ReadFile("testdata/frontmatter.md")
	res, _ := Render(src)
	if res.Title != "From Front Matter" || len(res.Tags) != 2 || res.Tags[0] != "alpha" {
		t.Fatalf("title=%q tags=%v", res.Title, res.Tags)
	}
	res, _ = Render([]byte("intro\n\n# First Heading\n"))
	if res.Title != "First Heading" {
		t.Fatalf("title=%q", res.Title)
	}
}

func TestMermaidOnlyWhenUsed(t *testing.T) {
	plain, _ := Render([]byte("# Hi\n"))
	if plain.HasMermaid || strings.Contains(string(plain.HTML), "mermaid") {
		t.Fatal("plain doc must not load mermaid")
	}
	m, _ := Render([]byte("```mermaid\ngraph TD\n```\n"))
	if !m.HasMermaid || !strings.Contains(string(m.HTML), "/_pa/assets/"+MermaidFile) {
		t.Fatal("mermaid doc must load mermaid")
	}
}

func TestHandler(t *testing.T) {
	h := Handler()
	for _, name := range []string{MermaidFile, "markdown.css", "chroma.css"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, AssetPrefix+name, nil))
		if rec.Code != 200 || rec.Body.Len() == 0 {
			t.Fatalf("%s: code %d len %d", name, rec.Code, rec.Body.Len())
		}
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, AssetPrefix+"nope.js", nil))
	if rec.Code != 404 || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("want 404, no-store; got %d %q", rec.Code, rec.Header().Get("Cache-Control"))
	}

	// A stored page links the plain names; Links swaps in the hashed ones,
	// which are served as immutable. The plain names are never cached blind.
	page, _ := Render([]byte("# Hi\n"))
	hashed := regexp.MustCompile(`"/_pa/assets/((?:markdown|chroma)-[0-9a-f]{12}\.css)"`)
	if hashed.Match(page.HTML) {
		t.Fatal("stored HTML must link the plain names")
	}
	found := hashed.FindAllStringSubmatch(string(Links(page.HTML)), -1)
	if len(found) != 2 {
		t.Fatalf("Links: %d hashed stylesheets, want 2", len(found))
	}
	for _, m := range found {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, AssetPrefix+m[1], nil))
		if rec.Code != 200 || !strings.Contains(rec.Header().Get("Cache-Control"), "immutable") {
			t.Fatalf("%s: %d %q", m[1], rec.Code, rec.Header().Get("Cache-Control"))
		}
	}
	for _, name := range []string{"markdown.css", "chroma.css"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, AssetPrefix+name, nil))
		if cc := rec.Header().Get("Cache-Control"); cc != "public, no-cache" || rec.Header().Get("ETag") == "" {
			t.Fatalf("%s: Cache-Control %q", name, cc)
		}
	}
	css, _ := Asset("chroma.css")
	if !strings.Contains(string(css), "prefers-color-scheme: dark") || !strings.Contains(string(css), ".chroma") {
		t.Fatal("chroma css missing dark/light")
	}
}
