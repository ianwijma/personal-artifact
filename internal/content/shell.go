package content

import (
	"bytes"
	"embed"
	"html/template"
	"net/http"
	"strconv"
	"strings"

	"github.com/ianwijma/personal-artifact/internal/db"
	"github.com/ianwijma/personal-artifact/internal/runtime"
)

// ShellVersion names the embedded shell.js and shell.css; bump it when either changes.
const ShellVersion = "4"

// Shell asset paths (served like the print assets).
const (
	ShellJSPath  = "/_pa/assets/shell-" + ShellVersion + ".js"
	ShellCSSPath = "/_pa/assets/shell-" + ShellVersion + ".css"
)

//go:embed shell/shell.html shell/shell.js shell/shell.css
var shellFS embed.FS

func shellAsset(name string) []byte {
	b, err := shellFS.ReadFile("shell/" + name)
	if err != nil {
		panic(err)
	}
	return b
}

// shellData is the data of shell/shell.html.
type shellData struct {
	Full         bool
	Slug         string
	Title        string
	VersionLabel string
	Version      int64
	Compare      bool
	FrameSrc     string
	EmbedURL     string
	PrintURL     string
	FramedURL    string
	FullURL      string
	Owner        bool
	Comments     bool
	Token        string
	FrameToken   string // token in the frame path (non-public pages)
	OpenComments bool
	Sandbox      string
	JS, CSS      string
}

func parseShellTemplate() *template.Template {
	return template.Must(template.ParseFS(shellFS, "shell/shell.html"))
}

// serveShell handles /page/ (framed) and /full/ (full page): the app shell
// around an /embed/ iframe. Same access matrix as /embed/; nothing about the
// page is written before that check passes.
func (s *Server) serveShell(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	prefix := "/page/"
	full := strings.HasPrefix(r.URL.Path, "/full/")
	if full {
		prefix = "/full/"
	}
	seg, _, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, prefix), "/")
	_, esub, hasSlash := strings.Cut(strings.TrimPrefix(r.URL.EscapedPath(), prefix), "/")
	slug, ver, cmp, ok := parseSeg(seg)
	if !ok {
		http.NotFound(w, r)
		return
	}
	if !hasSlash {
		esub = ""
	}
	q := r.URL.Query()
	if _, has := q["_pa"]; has {
		// Old print/review links: the bare content view.
		to := "/embed/" + seg + "/" + esub
		if r.URL.RawQuery != "" {
			to += "?" + r.URL.RawQuery
		}
		w.Header().Set("Location", to)
		w.WriteHeader(http.StatusMovedPermanently)
		return
	}

	p, owner, ok := s.checkAccess(w, r, slug)
	if !ok {
		return
	}

	frameSeg, tail := seg, seg
	if !strings.Contains(seg, "@") {
		if n, err := strconv.ParseInt(q.Get("v"), 10, 64); err == nil && n >= 1 {
			ver = n
			frameSeg = slug + "@" + strconv.FormatInt(n, 10)
			tail += "?v=" + strconv.FormatInt(n, 10)
		}
	}

	shown := p.CurrentVersion
	label := "v" + strconv.FormatInt(shown, 10)
	switch {
	case cmp > 0:
		shown = cmp
		label = "v" + strconv.FormatInt(ver, 10) + " → v" + strconv.FormatInt(cmp, 10)
	case ver > 0 && ver != p.CurrentVersion:
		shown = ver
		label = "v" + strconv.FormatInt(ver, 10) + " of " + strconv.FormatInt(p.CurrentVersion, 10)
	}

	d := shellData{
		Full: full, Slug: p.Slug, Title: p.Title, VersionLabel: label, Version: shown, Compare: cmp > 0,
		FrameSrc:     "/embed/" + frameSeg + "/" + esub,
		EmbedURL:     strings.TrimRight(s.deps.Config.PublicURL, "/") + "/embed/" + frameSeg + "/",
		PrintURL:     "/embed/" + frameSeg + "/?_pa=print",
		Owner:        owner,
		Comments:     owner || p.ViewerComments,
		OpenComments: q.Get("comments") == "1",
		JS:           ShellJSPath, CSS: ShellCSSPath,
	}
	d.FramedURL, d.FullURL = "/page/"+tail, "/full/"+tail
	if d.Title == "" {
		d.Title = p.Slug
	}
	if s.deps.Config.PageSandbox {
		d.Sandbox = "allow-scripts allow-forms allow-popups allow-popups-to-escape-sandbox allow-modals allow-downloads"
	}
	kind := viewerKind(p.ShareMode)
	if owner {
		kind = runtime.KindOwner
	}
	if !owner && p.ViewerComments || p.ShareMode != db.SharePublic {
		tok := s.signer.Mint(runtime.Claims{PageID: p.ID, Created: p.CreatedAt, Version: shown, Epoch: p.ShareEpoch, Kind: kind}, s.deps.Now())
		if !owner && p.ViewerComments {
			d.Token = tok
		}
		if p.ShareMode != db.SharePublic {
			// The sandboxed frame sends no cookie: its path carries the token.
			d.FrameToken = tok
			d.FrameSrc = "/embed/~" + tok + "/" + frameSeg + "/" + esub
		}
	}

	var buf bytes.Buffer
	if err := s.shell.ExecuteTemplate(&buf, "shell", d); err != nil {
		s.fail(w, "shell template", err)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "private, no-cache")
	h.Set("Vary", "Cookie")
	h.Set("X-Robots-Tag", "noindex, nofollow")
	h.Set("Content-Length", strconv.Itoa(buf.Len()))
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(buf.Bytes())
	}
}
