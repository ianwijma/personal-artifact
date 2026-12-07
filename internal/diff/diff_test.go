package diff

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const pre = "<!doctype html><html><head><title>T</title><style>p{color:red}</style></head><body>"
const post = "</body></html>"

func page(body string) []byte { return []byte(pre + body + post) }

func body(t *testing.T, b []byte) string {
	t.Helper()
	s := string(b)
	i := strings.Index(s, "<body>")
	j := strings.LastIndex(s, "</body>")
	if i < 0 || j < 0 {
		t.Fatalf("no body in %q", s)
	}
	return s[i+len("<body>") : j]
}

func TestMarks(t *testing.T) {
	cases := []struct {
		name, a, b, want string
		add, del         int
	}{
		{"added word", "<p>one two three</p>", "<p>one two new three</p>",
			`<p>one two <ins class="pa-add">new</ins> three</p>`, 1, 0},
		{"removed word", "<p>one two three</p>", "<p>one three</p>",
			`<p>one <del class="pa-del">two</del> three</p>`, 0, 1},
		{"replaced", "<p>one two three</p>", "<p>one 2 three</p>",
			`<p>one <del class="pa-del">two</del> <ins class="pa-add">2</ins> three</p>`, 1, 1},
		{"added phrase is one ins", "<p>a d</p>", "<p>a b c d</p>",
			`<p>a <ins class="pa-add">b c</ins> d</p>`, 2, 0},
		{"removed at the end", "<p>a</p><p>b</p>", "<p>a</p>",
			`<p>a <del class="pa-del">b</del></p>`, 0, 1},
		{"moved paragraph is remove plus add", "<p>alpha beta</p><p>gamma delta</p>", "<p>gamma delta</p><p>alpha beta</p>",
			`<p><ins class="pa-add">gamma delta</ins></p><p>alpha beta <del class="pa-del">gamma delta</del></p>`, 2, 2},
		{"script and style text ignored", "<p>x</p><script>var a=1</script>", "<p>x</p><script>var a=2</script>",
			`<p>x</p><script>var a=2</script>`, 0, 0},
		{"svg text left as in b", `<p>a</p><svg><text>old</text></svg>`, `<p>a b</p><svg><text>new</text></svg>`,
			`<p>a <ins class="pa-add">b</ins></p><svg><text>new</text></svg>`, 1, 0},
		{"markup outside marks unchanged", `<div class="k"><b>bold</b> text</div>`, `<div class="k"><b>bold</b> more text</div>`,
			`<div class="k"><b>bold</b> <ins class="pa-add">more</ins> text</div>`, 1, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := Compare(page(c.a), page(c.b), 0)
			if got := body(t, r.HTML); got != c.want {
				t.Errorf("body:\n got %s\nwant %s", got, c.want)
			}
			if r.Added != c.add || r.Removed != c.del {
				t.Errorf("counts +%d -%d, want +%d -%d", r.Added, r.Removed, c.add, c.del)
			}
		})
	}
}

func TestLayoutChanged(t *testing.T) {
	a := page(`<p class="x">same text</p>`)
	b := page(`<p class="y">same text</p>`)
	r := Compare(a, b, 0)
	if !r.LayoutChanged || r.Added != 0 || r.Removed != 0 || string(r.HTML) != string(b) {
		t.Fatalf("%+v", r)
	}
	if r := Compare(a, a, 0); r.LayoutChanged {
		t.Fatalf("identical files reported as layout change")
	}
}

func TestTooLarge(t *testing.T) {
	r := Compare(page("<p>a</p>"), page("<p>b</p>"), 10)
	if !r.TooLarge || strings.Contains(string(r.HTML), "pa-") {
		t.Fatalf("%+v", r)
	}
}

func TestNewFileIsAllAdded(t *testing.T) {
	r := Compare(nil, page("<p>fresh words</p>"), 0)
	if r.Added != 2 || r.Removed != 0 {
		t.Fatalf("%+v", r)
	}
}

// TestGolden compares a whole document against testdata/*.golden.
func TestGolden(t *testing.T) {
	read := func(n string) []byte {
		b, err := os.ReadFile(filepath.Join("testdata", n))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	r := Compare(read("a.html"), read("b.html"), 0)
	want := string(read("ab.golden"))
	if string(r.HTML) != want {
		if os.Getenv("UPDATE_GOLDEN") != "" {
			_ = os.WriteFile(filepath.Join("testdata", "ab.golden"), r.HTML, 0o644)
		}
		t.Fatalf("golden mismatch:\n got %s\nwant %s", r.HTML, want)
	}
	if r.Added != 5 || r.Removed != 3 {
		t.Fatalf("counts +%d -%d", r.Added, r.Removed)
	}
}
