package markdown

import (
	"bytes"
	_ "embed"
	"fmt"
	"html/template"
	"strings"

	chromahtml "github.com/alecthomas/chroma/v2/formatters/html"
	"github.com/yuin/goldmark"
	highlighting "github.com/yuin/goldmark-highlighting/v2"
	meta "github.com/yuin/goldmark-meta"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/renderer"
	"github.com/yuin/goldmark/renderer/html"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

//go:embed template.html
var pageTemplateSrc string

var pageTemplate = template.Must(template.New("page").Parse(pageTemplateSrc))

// Result is a rendered Markdown document.
type Result struct {
	HTML       []byte   // complete page
	Title      string   // front matter title, else first "# " heading, else ""
	Tags       []string // front matter tags
	HasMermaid bool     // page loads the mermaid asset
}

var md = goldmark.New(
	goldmark.WithExtensions(
		extension.GFM,
		extension.Footnote,
		meta.Meta,
		highlighting.NewHighlighting(
			highlighting.WithFormatOptions(chromahtml.WithClasses(true)),
		),
		mermaidExt{},
	),
	goldmark.WithParserOptions(parser.WithAutoHeadingID()),
	goldmark.WithRendererOptions(html.WithUnsafe()),
)

// Render converts Markdown source to a full HTML page.
func Render(src []byte) (*Result, error) {
	pc := parser.NewContext()
	root := md.Parser().Parse(text.NewReader(src), parser.WithContext(pc))

	var body bytes.Buffer
	if err := md.Renderer().Render(&body, src, root); err != nil {
		return nil, fmt.Errorf("markdown: render: %w", err)
	}

	res := &Result{}
	data := meta.Get(pc)
	if t, ok := data["title"].(string); ok {
		res.Title = strings.TrimSpace(t)
	}
	switch tags := data["tags"].(type) {
	case []interface{}:
		for _, t := range tags {
			if s, ok := t.(string); ok && s != "" {
				res.Tags = append(res.Tags, s)
			}
		}
	case string:
		for _, s := range strings.Split(tags, ",") {
			if s = strings.TrimSpace(s); s != "" {
				res.Tags = append(res.Tags, s)
			}
		}
	}
	if res.Title == "" {
		res.Title = firstHeading(root, src)
	}
	res.HasMermaid = strings.Contains(body.String(), `<pre class="mermaid">`)

	var out bytes.Buffer
	err := pageTemplate.Execute(&out, map[string]any{
		"Title":       res.Title,
		"Body":        template.HTML(body.String()),
		"Mermaid":     res.HasMermaid,
		"MermaidFile": MermaidFile,
	})
	if err != nil {
		return nil, fmt.Errorf("markdown: template: %w", err)
	}
	res.HTML = out.Bytes()
	return res, nil
}

func firstHeading(root ast.Node, src []byte) string {
	var title string
	_ = ast.Walk(root, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if h, ok := n.(*ast.Heading); ok && entering && h.Level == 1 {
			title = strings.TrimSpace(string(h.Text(src))) //nolint:staticcheck
			return ast.WalkStop, nil
		}
		return ast.WalkContinue, nil
	})
	return title
}

// mermaidExt turns ```mermaid fenced blocks into <pre class="mermaid">.
type mermaidExt struct{}

var kindMermaid = ast.NewNodeKind("MermaidBlock")

type mermaidBlock struct {
	ast.BaseBlock
}

func (*mermaidBlock) Kind() ast.NodeKind           { return kindMermaid }
func (n *mermaidBlock) Dump(src []byte, level int) { ast.DumpHelper(n, src, level, nil, nil) }

type mermaidTransformer struct{}

func (mermaidTransformer) Transform(doc *ast.Document, reader text.Reader, pc parser.Context) {
	src := reader.Source()
	var found []*ast.FencedCodeBlock
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if fb, ok := n.(*ast.FencedCodeBlock); ok && entering && string(fb.Language(src)) == "mermaid" {
			found = append(found, fb)
		}
		return ast.WalkContinue, nil
	})
	for _, fb := range found {
		mb := &mermaidBlock{}
		mb.SetLines(fb.Lines())
		fb.Parent().ReplaceChild(fb.Parent(), fb, mb)
	}
}

type mermaidRenderer struct{}

func (mermaidRenderer) RegisterFuncs(reg renderer.NodeRendererFuncRegisterer) {
	reg.Register(kindMermaid, func(w util.BufWriter, src []byte, n ast.Node, entering bool) (ast.WalkStatus, error) {
		if entering {
			_, _ = w.WriteString(`<pre class="mermaid">`)
			lines := n.Lines()
			for i := 0; i < lines.Len(); i++ {
				seg := lines.At(i)
				_, _ = w.Write(util.EscapeHTML(seg.Value(src)))
			}
			_, _ = w.WriteString("</pre>\n")
		}
		return ast.WalkSkipChildren, nil
	})
}

func (mermaidExt) Extend(m goldmark.Markdown) {
	m.Parser().AddOptions(parser.WithASTTransformers(util.Prioritized(mermaidTransformer{}, 50)))
	m.Renderer().AddOptions(renderer.WithNodeRenderers(util.Prioritized(mermaidRenderer{}, 50)))
}
