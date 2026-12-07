// Package markdown renders Markdown pages to HTML (goldmark + chroma).
package markdown

import (
	_ "github.com/alecthomas/chroma/v2"
	_ "github.com/yuin/goldmark"
	_ "github.com/yuin/goldmark-highlighting/v2"
	_ "github.com/yuin/goldmark-meta"
)
