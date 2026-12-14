package content

import (
	"context"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/ianwijma/personal-artifact/internal/auth"
	"github.com/ianwijma/personal-artifact/internal/blob"
	"github.com/ianwijma/personal-artifact/internal/db"
	"github.com/ianwijma/personal-artifact/internal/markdown"
	"github.com/ianwijma/personal-artifact/internal/runtime"
)

var slugRe = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,38}[a-z0-9])?$`)

// parseSeg splits `<id>`, `<id>@<n>` or `<id>@<a>~<b>`. ver is 0 for the
// current version; for a compare view ver is a and cmp is b.
func parseSeg(seg string) (slug string, ver, cmp int64, ok bool) {
	slug, num, has := strings.Cut(seg, "@")
	if !slugRe.MatchString(slug) {
		return "", 0, 0, false
	}
	if !has {
		return slug, 0, 0, true
	}
	first, second, two := strings.Cut(num, "~")
	num1 := func(s string) (int64, bool) {
		n, err := strconv.ParseInt(s, 10, 64)
		return n, err == nil && n >= 1 && strconv.FormatInt(n, 10) == s
	}
	a, ok := num1(first)
	if !ok {
		return "", 0, 0, false
	}
	if !two {
		return slug, a, 0, true
	}
	b, ok := num1(second)
	if !ok {
		return "", 0, 0, false
	}
	return slug, a, b, true
}

// statusWriter remembers the status code ServeContent chose.
type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(c int) {
	w.status = c
	w.ResponseWriter.WriteHeader(c)
}

func (s *Server) servePage(w http.ResponseWriter, r *http.Request) {
	s.setPageHeaders(w.Header())
	// D42: the locked frame has an opaque origin, so a page's fetch/XHR, module
	// script or font request for its own files is cross-origin and needs CORS.
	// `*` never allows a request with cookies, so a clean (cookie-checked) path
	// stays unreadable from other sites; a tokenized path is authorised by its token.
	w.Header().Set("Access-Control-Allow-Origin", "*")
	if r.Method == http.MethodOptions {
		// Preflight (a fetch with its own request headers): the same answer for every path.
		w.Header().Set("Access-Control-Allow-Methods", "GET, HEAD")
		w.Header().Set("Access-Control-Allow-Headers", "*")
		w.Header().Set("Access-Control-Max-Age", "600")
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	rest := strings.TrimPrefix(r.URL.Path, "/embed/")
	tok, tokenized := "", false
	if strings.HasPrefix(rest, "~") {
		// Tokenized path /embed/~<token>/<seg>/...: the token alone authorises.
		t, after, has := strings.Cut(rest[1:], "/")
		if !has || t == "" {
			http.NotFound(w, r)
			return
		}
		tok, tokenized, rest = t, true, after
	}
	seg, sub, hasSlash := strings.Cut(rest, "/")
	slug, ver, cmp, ok := parseSeg(seg)
	if !ok {
		http.NotFound(w, r)
		return
	}
	base, redirCode := "/embed/", http.StatusMovedPermanently
	if tokenized {
		base, redirCode = "/embed/~"+tok+"/", http.StatusFound
	}
	if !hasSlash {
		redirect(w, r, base+seg+"/", redirCode)
		return
	}
	sub = "/" + sub
	ctx := r.Context()

	var p db.Page
	var owner bool
	kind := ""
	if tokenized {
		p, kind, ok = s.checkToken(w, r, tok, slug)
		owner = kind == runtime.KindOwner
	} else {
		p, owner, ok = s.checkAccess(w, r, slug)
	}
	if !ok {
		return
	}

	// Access granted. Resolve version and file.
	vnum := p.CurrentVersion
	if ver > 0 {
		vnum = ver
	}
	var from *db.Version // compare view: version a
	if cmp > 0 {
		vnum = cmp
	}
	if vnum < 1 {
		http.NotFound(w, r)
		return
	}
	v, err := s.deps.DB.GetVersion(ctx, p.ID, vnum)
	if errors.Is(err, db.ErrNotFound) {
		http.NotFound(w, r)
		return
	} else if err != nil {
		s.fail(w, "get version", err)
		return
	}
	if cmp > 0 {
		va, err := s.deps.DB.GetVersion(ctx, p.ID, ver)
		if errors.Is(err, db.ErrNotFound) {
			http.NotFound(w, r)
			return
		} else if err != nil {
			s.fail(w, "get version", err)
			return
		}
		from = &va
	}
	vf, to, found, err := s.resolve(ctx, v, sub)
	if err != nil {
		s.fail(w, "resolve", err)
		return
	}
	if to != "" {
		redirect(w, r, base+seg+to, redirCode)
		return
	}
	status := http.StatusOK
	if !found {
		// Archive 404.html with status 404, else plain 404.
		nf, ok, err := s.versionFile(ctx, v.ID, "404.html")
		if err != nil {
			s.fail(w, "404.html", err)
			return
		}
		if !ok {
			http.NotFound(w, r)
			return
		}
		vf, status = nf, http.StatusNotFound
	}

	public := p.ShareMode == db.SharePublic && !tokenized
	if owner && kind == "" {
		kind = runtime.KindOwner
	} else if kind == "" {
		kind = viewerKind(p.ShareMode)
	}
	if !tokenized && p.ShareMode != db.SharePublic && runtime.IsHTML(vf.ContentType) {
		// A sandboxed document sends no cookie on its subresource requests:
		// hand the page a tokenized path so they carry the token instead.
		tok := s.mintPathToken(p, owner)
		w.Header().Set("Cache-Control", "private, no-cache")
		w.Header().Set("Vary", "Cookie")
		redirect(w, r, "/embed/~"+tok+"/"+strings.TrimPrefix(r.URL.EscapedPath(), "/embed/"), http.StatusFound)
		return
	}
	h := w.Header()
	switch {
	case ver > 0 && public:
		h.Set("Cache-Control", "max-age=31536000, immutable")
	case ver > 0:
		h.Set("Cache-Control", "private, max-age=31536000, immutable")
	case public:
		h.Set("Cache-Control", "public, no-cache")
	}
	if !public {
		// Tokenized HTML too: the injected page token's kind depends on the owner cookie.
		h.Set("Vary", "Cookie")
	}
	s.serveFile(w, r, p, vf, status, view{
		version: vnum, current: ver == 0 && cmp == 0, kind: kind, tokenized: tokenized,
		from: from, to: v, print: r.URL.Query().Get("_pa") == "print",
		preview: r.URL.Query().Get("_pa") == "preview",
	})
}

// checkToken authorises a tokenized /embed/ request by its path token alone
// (grant cookies are ignored): signature, expiry, page, share_epoch, trash and
// link expiry, and the page's current share settings must still allow the way
// in the token was minted for. The returned kind is the page token kind for the
// injected runtime tag: owner only if this very request carries the owner
// session cookie, else link or password as proven, else public (never owner).
// On failure a frame navigation gets a small 401 page (a login page cannot
// render in a frame), a document navigation is sent to the clean URL (which
// runs the cookie check and mints a new token); anything else gets 403.
func (s *Server) checkToken(w http.ResponseWriter, r *http.Request, tok, slug string) (p db.Page, kind string, ok bool) {
	c, p, err := s.signer.VerifyPath(r.Context(), s.deps.DB, tok, s.deps.Now())
	if err == nil && p.Slug == slug {
		switch {
		case s.deps.Auth.OwnerFromRequest(r):
			kind = runtime.KindOwner
		case c.Via == runtime.ViaLink:
			kind = runtime.KindLink
		case c.Via == runtime.ViaPassword:
			kind = runtime.KindPassword
		default:
			kind = runtime.KindPublic
		}
		return p, kind, true
	}
	if isFrameRequest(r) {
		expired(w)
		return db.Page{}, "", false
	}
	if isDocumentRequest(r) {
		redirect(w, r, "/embed/"+strings.TrimPrefix(r.URL.EscapedPath(), "/embed/~"+tok+"/"), http.StatusFound)
		return db.Page{}, "", false
	}
	http.Error(w, "forbidden", http.StatusForbidden)
	return db.Page{}, "", false
}

// mintPathToken signs the path token a sandboxed document's file requests carry.
func (s *Server) mintPathToken(p db.Page, owner bool) string {
	via := runtime.ViaOwner
	if !owner {
		switch p.ShareMode {
		case db.ShareLink:
			via = runtime.ViaLink
		case db.SharePassword:
			via = runtime.ViaPassword
		}
	}
	return s.signer.MintPath(runtime.PathClaims{PageID: p.ID, Created: p.CreatedAt, Epoch: p.ShareEpoch, Via: via}, s.deps.Now())
}

// isFrameRequest reports whether the browser is navigating a frame.
func isFrameRequest(r *http.Request) bool {
	d := r.Header.Get("Sec-Fetch-Dest")
	return d == "iframe" || d == "frame"
}

// expired answers a frame whose access cannot be proven. It is the same
// response for unknown, private, trashed and expired pages.
func expired(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusUnauthorized)
	_, _ = io.WriteString(w, "<!doctype html><meta charset=\"utf-8\"><title>Expired</title><p>This view has expired. Reload the page.</p>")
}

// isDocumentRequest reports whether the browser is navigating to a document
// (top level or a frame) rather than fetching a subresource.
func isDocumentRequest(r *http.Request) bool {
	switch r.Header.Get("Sec-Fetch-Dest") {
	case "document", "iframe", "frame":
		return true
	case "":
		return strings.Contains(r.Header.Get("Accept"), "text/html")
	}
	return false
}

// viewerKind is the page token kind of a non-owner viewer.
func viewerKind(mode string) string {
	switch mode {
	case db.ShareLink:
		return runtime.KindLink
	case db.SharePassword:
		return runtime.KindPassword
	}
	return runtime.KindPublic
}

// checkAccess is the access matrix shared by /embed/, /page/ and /full/. When
// it returns ok=false the response (404, 410 or redirect) is already written.
func (s *Server) checkAccess(w http.ResponseWriter, r *http.Request, slug string) (p db.Page, owner, ok bool) {
	now := s.deps.Now()
	owner = s.deps.Auth.OwnerFromRequest(r)
	p, err := s.deps.DB.GetPageBySlug(r.Context(), slug)
	missing := errors.Is(err, db.ErrNotFound)
	if err != nil && !missing {
		s.fail(w, "get page", err)
		return p, owner, false
	}
	dead := !missing && (p.TrashedAt != nil || (p.ExpiresAt != nil && *p.ExpiresAt <= now.Unix()))

	if owner {
		if missing {
			http.NotFound(w, r)
			return p, owner, false
		}
		if dead {
			gone(w)
			return p, owner, false
		}
		return p, owner, true
	}
	if missing || dead {
		deny(w, r, loginURL(slug))
		return p, owner, false
	}
	if to := s.denyRedirect(r, p, now); to != "" {
		deny(w, r, to)
		return p, owner, false
	}
	return p, owner, true
}

// deny sends a non-owner without access to the login page, or, when a frame is
// navigating (a login page cannot render there), the small expired page.
func deny(w http.ResponseWriter, r *http.Request, to string) {
	if isFrameRequest(r) {
		expired(w)
		return
	}
	redirect(w, r, to, http.StatusFound)
}

// view describes what an /embed/ request resolved to, for the runtime tag.
type view struct {
	version int64
	current bool
	kind    string // viewer kind for the page token

	tokenized bool // served on /embed/~<token>/...: never `public` caching, no Vary

	from  *db.Version // compare view: version a (version b is `to`)
	to    db.Version
	print bool // ?_pa=print

	preview bool // ?_pa=preview: a gallery card preview, not a visit (D37): never counted
}

// resolve maps a sub-path to a version file (spec section 8): `/` is the entry,
// `dir/` is dir/index.html, a missing `x` falls back to `x.html`. A bare
// `dir` that has an index redirects to `dir/` (redirect = that suffix).
func (s *Server) resolve(ctx context.Context, v db.Version, sub string) (vf db.VersionFile, redirectTo string, found bool, err error) {
	try := func(name string) bool {
		if err != nil {
			return false
		}
		var ok bool
		vf, ok, err = s.versionFile(ctx, v.ID, name)
		return ok
	}
	switch {
	case sub == "/":
		found = try(v.Entry)
	case strings.HasSuffix(sub, "/"):
		found = try(sub[1:] + "index.html")
	default:
		name := sub[1:]
		if try(name) || try(name+".html") {
			found = true
		} else if try(name + "/index.html") {
			return vf, sub + "/", false, err
		}
	}
	return vf, "", found, err
}

func (s *Server) versionFile(ctx context.Context, versionID int64, name string) (db.VersionFile, bool, error) {
	f, err := s.deps.DB.GetVersionFile(ctx, versionID, name)
	if errors.Is(err, db.ErrNotFound) {
		return db.VersionFile{}, false, nil
	}
	return f, err == nil, err
}

func (s *Server) serveFile(w http.ResponseWriter, r *http.Request, p db.Page, vf db.VersionFile, status int, v view) {
	rc, _, err := s.deps.Blob.Open(r.Context(), blob.BlobKey(vf.BlobSHA256))
	if err != nil {
		s.fail(w, "open blob", err)
		return
	}
	defer rc.Close()
	h := w.Header()
	ct := vf.ContentType
	if ct == "" {
		ct = "application/octet-stream"
	}
	h.Set("Content-Type", ct) // stored type; never sniffed
	isHTML := runtime.IsHTML(ct)
	if isHTML {
		// From M4 HTML is always no-cache (it carries a fresh page token).
		if p.ShareMode == db.SharePublic && v.kind != runtime.KindOwner && !v.tokenized {
			h.Set("Cache-Control", "public, no-cache")
		} else {
			if p.ShareMode == db.SharePublic && !v.tokenized {
				h.Add("Vary", "Cookie")
			}
			h.Set("Cache-Control", "private, no-cache")
		}
	}
	withRuntime := s.deps.Config.Runtime && vf.Size <= runtime.MaxInjectBytes
	compare := v.from != nil && status == http.StatusOK
	if isHTML && (withRuntime || compare || v.print) {
		body, err := io.ReadAll(rc)
		if err != nil {
			s.fail(w, "read blob", err)
			return
		}
		tags := ""
		if compare {
			var tag string
			body, tag, err = s.compareBody(r.Context(), v, vf, body)
			if err != nil {
				s.fail(w, "compare", err)
				return
			}
			tags += tag
		}
		if v.print {
			tags += runtime.PrintTag()
		}
		if withRuntime {
			tok := s.signer.Mint(runtime.Claims{PageID: p.ID, Created: p.CreatedAt, Version: v.version, Epoch: p.ShareEpoch, Kind: v.kind}, s.deps.Now())
			tags += runtime.Tag(runtime.TagParams{
				Slug: p.Slug, Version: v.version, Current: v.current, Token: tok, Origin: s.deps.Config.PublicURL,
				Comments: p.ViewerComments,
			})
		}
		body = runtime.Inject(markdown.Links(body), tags)
		h.Set("Content-Length", strconv.Itoa(len(body)))
		w.WriteHeader(status)
		if r.Method != http.MethodHead {
			_, _ = w.Write(body)
		}
		if status == http.StatusOK && !v.preview {
			s.countView(r, p, isHTML)
		}
		return
	}
	if status != http.StatusOK {
		h.Set("Content-Length", strconv.FormatInt(vf.Size, 10))
		w.WriteHeader(status)
		if r.Method != http.MethodHead {
			_, _ = io.Copy(w, rc)
		}
		return
	}
	h.Set("ETag", `"`+vf.BlobSHA256+`"`)
	sw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
	http.ServeContent(sw, r, "", time.Time{}, rc)
	if sw.status == http.StatusOK && !v.preview {
		s.countView(r, p, isHTML)
	}
}

// countView runs for every 200 response under /page/. Only a request that
// serves the HTML document is a visit: it throttles last_viewed_at and, for
// GET, counts a view. Sub-files (assets) never do.
func (s *Server) countView(r *http.Request, p db.Page, isHTML bool) {
	if !isHTML {
		return
	}
	s.touchViewed(r.Context(), p.ID)
	if s.deps.Stats != nil && isHTML && r.Method == http.MethodGet {
		s.deps.Stats.Hit(p.ID, auth.ClientIP(r, s.deps.Config.TrustedProxies), r.UserAgent(), s.deps.Now())
	}
}

// touchViewed writes last_viewed_at at most once per hour per page.
func (s *Server) touchViewed(ctx context.Context, pageID int64) {
	now := s.deps.Now()
	s.viewedMu.Lock()
	last, ok := s.viewed[pageID]
	if ok && now.Sub(last) < time.Hour {
		s.viewedMu.Unlock()
		return
	}
	s.viewed[pageID] = now
	s.viewedMu.Unlock()
	if err := s.deps.DB.TouchPageViewed(ctx, pageID, now.Unix()); err != nil {
		s.deps.Logger.Warn("touch last_viewed_at", "err", err)
	}
}

// denyRedirect applies the share mode to a non-owner. It returns "" when the
// request may proceed, else the redirect target (no existence oracle).
func (s *Server) denyRedirect(r *http.Request, p db.Page, now time.Time) string {
	switch p.ShareMode {
	case db.SharePublic:
		return ""
	case db.ShareLink:
		if s.hasGrant(r, p, auth.GrantLink, now) {
			return ""
		}
	case db.SharePassword:
		if s.hasGrant(r, p, auth.GrantPassword, now) {
			return ""
		}
		return "/_pa/login/" + p.Slug
	}
	return loginURL(p.Slug)
}

// hasGrant checks the grant cookie: signature, page, share_epoch, expiry, and
// that its kind is the one the current mode accepts.
func (s *Server) hasGrant(r *http.Request, p db.Page, want string, now time.Time) bool {
	if want == auth.GrantLink && linkExpired(p, now) {
		return false
	}
	c, err := r.Cookie(auth.GrantCookieName(p.Slug, s.deps.Auth.Dev))
	if err != nil {
		return false
	}
	kind, ok := auth.VerifyGrant(s.deps.Config.SecretKey, c.Value, auth.PageKey(p.Slug, p.ID, p.CreatedAt), p.ShareEpoch, now.Unix())
	return ok && kind == want
}

// linkExpired reports whether a link-mode page's share link has expired
// (spec section 17). The owner is never affected.
func linkExpired(p db.Page, now time.Time) bool {
	return p.ShareMode == db.ShareLink && p.ShareExpiresAt != nil && *p.ShareExpiresAt <= now.Unix()
}

func loginURL(slug string) string {
	if !slugRe.MatchString(slug) {
		return "/login"
	}
	return "/login?next=/page/" + slug
}

func redirect(w http.ResponseWriter, r *http.Request, to string, code int) {
	if r.URL.RawQuery != "" && !strings.Contains(to, "?") {
		to += "?" + r.URL.RawQuery
	}
	w.Header().Set("Location", to)
	w.WriteHeader(code)
}

func gone(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusGone)
	_, _ = io.WriteString(w, "<!doctype html><meta charset=\"utf-8\"><title>Gone</title><p>This page has been removed.</p>")
}

func (s *Server) fail(w http.ResponseWriter, what string, err error) {
	s.deps.Logger.Error("content: "+what, "err", err)
	http.Error(w, "internal error", http.StatusInternalServerError)
}
