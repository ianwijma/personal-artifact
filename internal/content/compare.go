package content

import (
	"context"
	"encoding/json"
	"html"
	"strconv"

	"github.com/ianwijma/personal-artifact/internal/db"
	"github.com/ianwijma/personal-artifact/internal/diff"
)

// compareBody replaces an HTML body of version b with its marked copy and
// returns the tags (stylesheet and script with the summary) for the top bar.
func (s *Server) compareBody(ctx context.Context, v view, vf db.VersionFile, body []byte) ([]byte, string, error) {
	fa, _, err := s.versionFile(ctx, v.from.ID, vf.Path)
	if err != nil {
		return nil, "", err
	}
	res, err := s.diff.Marked(ctx, fa, vf)
	if err != nil {
		return nil, "", err
	}
	if !res.TooLarge {
		body = res.HTML
	}
	sum, err := s.diff.Summarize(ctx, *v.from, v.to)
	if err != nil {
		return nil, "", err
	}
	note := ""
	switch {
	case res.TooLarge:
		note = "Too large to compare: no changes marked."
	case res.LayoutChanged:
		note = "Layout changed (text is equal)."
	}
	files, _ := json.Marshal(sum.Files)
	tag := `<link rel="stylesheet" href="` + diff.CSSPath + `"><script src="` + diff.JSPath + `"` +
		` data-pa-a="` + strconv.FormatInt(v.from.Number, 10) + `"` +
		` data-pa-b="` + strconv.FormatInt(v.to.Number, 10) + `"` +
		` data-pa-added="` + strconv.Itoa(sum.AddedWords) + `"` +
		` data-pa-removed="` + strconv.Itoa(sum.RemovedWords) + `"` +
		` data-pa-note="` + html.EscapeString(note) + `"` +
		` data-pa-files="` + html.EscapeString(string(files)) + `"></script>`
	return body, tag, nil
}
