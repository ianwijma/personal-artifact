// Package diff marks the text changes between two versions of an HTML file
// (spec section 19): added words in b are wrapped in <ins class="pa-add">,
// removed words are inserted as <del class="pa-del"> where they used to be.
package diff

import (
	"bytes"
	"strings"
	"time"
	"unicode"

	"github.com/sergi/go-diff/diffmatchpatch"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// Result is the outcome of comparing two HTML documents.
type Result struct {
	HTML          []byte // b with marks (b unchanged when nothing is marked)
	Added         int    // words added
	Removed       int    // words removed
	LayoutChanged bool   // text equal but the HTML differs
	TooLarge      bool   // over the size limit: no marks
}

// Compare diffs the visible text of a (may be nil) against b. Inputs over
// maxBytes (when > 0) are not parsed: the result has TooLarge set.
func Compare(a, b []byte, maxBytes int) Result {
	if maxBytes > 0 && (len(a) > maxBytes || len(b) > maxBytes) {
		return Result{HTML: b, TooLarge: true}
	}
	if bytes.Equal(a, b) {
		return Result{HTML: b}
	}
	ta := parse(a)
	tb := parse(b)
	aw := words(ta)
	bw := words(tb)

	diffs := wordDiff(aw.list(), bw.list())
	removedAt := map[int][]string{} // b word index -> removed words placed before it
	added := make([]bool, len(bw.toks))
	i, j, nAdd, nDel := 0, 0, 0, 0
	for _, d := range diffs {
		n := runeCount(d.Text)
		switch d.Type {
		case diffmatchpatch.DiffEqual:
			i += n
			j += n
		case diffmatchpatch.DiffInsert:
			for k := 0; k < n; k++ {
				added[j+k] = true
			}
			j += n
			nAdd += n
		case diffmatchpatch.DiffDelete:
			for k := 0; k < n; k++ {
				removedAt[j] = append(removedAt[j], aw.toks[i+k].text)
			}
			i += n
			nDel += n
		}
	}
	res := Result{Added: nAdd, Removed: nDel}
	if nAdd == 0 && nDel == 0 {
		res.HTML = b
		res.LayoutChanged = true
		return res
	}
	mark(bw, added, removedAt)
	var out bytes.Buffer
	if err := html.Render(&out, tb); err != nil {
		res.HTML = b
		return res
	}
	res.HTML = out.Bytes()
	return res
}

type token struct {
	node       *html.Node
	start, end int // byte offsets in node.Data
	text       string
}

type wordList struct {
	toks []token
	body *html.Node
}

func (w wordList) list() []string {
	out := make([]string, len(w.toks))
	for i, t := range w.toks {
		out[i] = t.text
	}
	return out
}

func parse(data []byte) *html.Node {
	n, err := html.Parse(bytes.NewReader(data))
	if err != nil || n == nil {
		n, _ = html.Parse(strings.NewReader(""))
	}
	return n
}

func skipped(n *html.Node) bool {
	if n.Type != html.ElementNode {
		return false
	}
	if n.Namespace != "" { // inline SVG / MathML: <ins>/<del> would not render
		return true
	}
	switch n.DataAtom {
	case atom.Script, atom.Style, atom.Template, atom.Noscript, atom.Head, atom.Title, atom.Textarea,
		atom.Xmp, atom.Iframe, atom.Noembed, atom.Noframes, atom.Plaintext:
		return true
	}
	return false
}

// words collects the words of all visible text nodes in document order.
func words(root *html.Node) wordList {
	w := wordList{body: root}
	var walk func(n *html.Node)
	walk = func(n *html.Node) {
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			switch {
			case c.Type == html.TextNode:
				scan(c, &w)
			case c.Type == html.ElementNode && !skipped(c):
				walk(c)
			}
		}
	}
	walk(root)
	return w
}

func scan(n *html.Node, w *wordList) {
	s := n.Data
	start := -1
	for i, r := range s {
		if unicode.IsSpace(r) {
			if start >= 0 {
				w.toks = append(w.toks, token{n, start, i, s[start:i]})
				start = -1
			}
		} else if start < 0 {
			start = i
		}
	}
	if start >= 0 {
		w.toks = append(w.toks, token{n, start, len(s), s[start:]})
	}
}

func runeCount(s string) int { return len([]rune(s)) }

// wordDiff diffs two word lists: every distinct word becomes one rune, so the
// character diff of go-diff is a word diff.
func wordDiff(a, b []string) []diffmatchpatch.Diff {
	ids := map[string]rune{}
	next := rune(0x100)
	enc := func(ws []string) string {
		rs := make([]rune, len(ws))
		for i, w := range ws {
			r, ok := ids[w]
			if !ok {
				r = next
				next++
				if next == 0xD800 { // skip the surrogate range
					next = 0xE000
				}
				ids[w] = r
			}
			rs[i] = r
		}
		return string(rs)
	}
	ea, eb := enc(a), enc(b)
	dmp := diffmatchpatch.New()
	dmp.DiffTimeout = 2 * time.Second
	return dmp.DiffMain(ea, eb, false)
}

// mark rewrites the text nodes of b's tree: added words get <ins>, removed
// words are inserted as <del> before the word they preceded.
func mark(w wordList, added []bool, removedAt map[int][]string) {
	// Group tokens by node (they are in document order).
	type group struct {
		node *html.Node
		idx  []int
	}
	var groups []group
	for i, t := range w.toks {
		if len(groups) == 0 || groups[len(groups)-1].node != t.node {
			groups = append(groups, group{node: t.node})
		}
		g := &groups[len(groups)-1]
		g.idx = append(g.idx, i)
	}
	tail := removedAt[len(w.toks)]
	for gi, g := range groups {
		touched := false
		for _, i := range g.idx {
			if added[i] || len(removedAt[i]) > 0 {
				touched = true
			}
		}
		last := gi == len(groups)-1 && len(tail) > 0
		if !touched && !last {
			continue
		}
		rebuild(g.node, w.toks, g.idx, added, removedAt, tail, last)
	}
	if len(groups) == 0 && len(tail) > 0 {
		// b has no text at all: put the removed words at the end of the body.
		if body := findBody(w.body); body != nil {
			body.AppendChild(delNode(tail))
		}
	}
}

func findBody(n *html.Node) *html.Node {
	if n.Type == html.ElementNode && n.DataAtom == atom.Body {
		return n
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if b := findBody(c); b != nil {
			return b
		}
	}
	return nil
}

func delNode(ws []string) *html.Node {
	d := &html.Node{Type: html.ElementNode, DataAtom: atom.Del, Data: "del",
		Attr: []html.Attribute{{Key: "class", Val: "pa-del"}}}
	d.AppendChild(&html.Node{Type: html.TextNode, Data: strings.Join(ws, " ")})
	return d
}

func rebuild(n *html.Node, toks []token, idx []int, added []bool, removedAt map[int][]string, tail []string, last bool) {
	s := n.Data
	var nodes []*html.Node
	text := func(t string) {
		if t != "" {
			nodes = append(nodes, &html.Node{Type: html.TextNode, Data: t})
		}
	}
	var ins *html.Node
	flush := func() { ins = nil }
	pos := 0
	for _, i := range idx {
		t := toks[i]
		gap := s[pos:t.start] // whitespace before the word
		if rm := removedAt[i]; len(rm) > 0 {
			flush()
			text(gap)
			gap = ""
			nodes = append(nodes, delNode(rm))
			text(" ")
		}
		if added[i] {
			if ins != nil {
				// continue the open <ins>: the gap stays inside it
				ins.AppendChild(&html.Node{Type: html.TextNode, Data: gap + t.text})
			} else {
				text(gap)
				ins = &html.Node{Type: html.ElementNode, DataAtom: atom.Ins, Data: "ins",
					Attr: []html.Attribute{{Key: "class", Val: "pa-add"}}}
				ins.AppendChild(&html.Node{Type: html.TextNode, Data: t.text})
				nodes = append(nodes, ins)
			}
		} else {
			flush()
			text(gap + t.text)
		}
		pos = t.end
	}
	flush()
	text(s[pos:])
	if last {
		text(" ")
		nodes = append(nodes, delNode(tail))
	}
	for _, c := range nodes {
		n.Parent.InsertBefore(c, n)
	}
	n.Parent.RemoveChild(n)
}
