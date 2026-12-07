package markdown

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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
	if rec.Code != 404 {
		t.Fatalf("want 404 got %d", rec.Code)
	}
	css, _ := Asset("chroma.css")
	if !strings.Contains(string(css), "prefers-color-scheme: dark") || !strings.Contains(string(css), ".chroma") {
		t.Fatal("chroma css missing dark/light")
	}
}
