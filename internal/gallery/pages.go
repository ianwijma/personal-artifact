package gallery

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// Subsets of the API's JSON shapes (internal/api) that the templates use.
type pageView struct {
	Slug          string   `json:"slug"`
	URL           string   `json:"url"`
	SecretURL     string   `json:"secret_url"`
	Version       int64    `json:"version"`
	Title         string   `json:"title"`
	ShareMode     string   `json:"share_mode"`
	ExpiresAt     *string  `json:"expires_at"`
	TrashedAt     *string  `json:"trashed_at"`
	TrashReason   string   `json:"trash_reason"`
	Tags          []string `json:"tags"`
	Account       string   `json:"account"`
	CreatedAt     string   `json:"created_at"`
	UpdatedAt     string   `json:"updated_at"`
	VersionsCount *int     `json:"versions_count"`

	ShareExpiresAt *string `json:"share_expires_at"`
	ViewsTotal     int64   `json:"views_total"`
	Views30d       int64   `json:"views_30d"`
	LastViewedAt   *string `json:"last_viewed_at"`

	ViewerComments bool `json:"viewer_comments"`

	SizeBytes     int64    `json:"size_bytes"`
	VersionsBytes int64    `json:"versions_bytes"`
	Allow         []string `json:"allow"`
	Files         struct {
		Count           int64 `json:"count"`
		Bytes           int64 `json:"bytes"`
		MaxFileMB       int64 `json:"max_file_mb"`
		MaxPageMB       int64 `json:"max_page_mb"`
		CustomFileLimit bool  `json:"custom_file_limit"`
		CustomPageLimit bool  `json:"custom_page_limit"`
	} `json:"files"`
}

// fileView is one file stored by the page.
type fileView struct {
	Name        string `json:"name"`
	Size        int64  `json:"size"`
	ContentType string `json:"content_type"`
	UpdatedAt   string `json:"updated_at"`
}

type versionView struct {
	Number    int64  `json:"number"`
	Kind      string `json:"kind"`
	Title     string `json:"title"`
	SizeBytes int64  `json:"size_bytes"`
	FileCount int64  `json:"file_count"`
	Account   string `json:"account"`
	Current   bool   `json:"current"`
	CreatedAt string `json:"created_at"`
}

type tokenView struct {
	ID         int64   `json:"id"`
	Label      string  `json:"label"`
	Prefix     string  `json:"prefix"`
	CreatedAt  string  `json:"created_at"`
	LastUsedAt *string `json:"last_used_at"`
	RevokedAt  *string `json:"revoked_at"`
}

func (g *Gallery) tokenList(r *http.Request) ([]tokenView, error) {
	var out struct {
		Tokens []tokenView `json:"tokens"`
	}
	err := g.api(r, "/api/v1/tokens", &out)
	return out.Tokens, err
}

// DiskBytes is everything the page keeps on disk: all versions plus stored files.
func (p pageView) DiskBytes() int64 { return p.VersionsBytes + p.Files.Bytes }

// listSorts are the sort choices of the overview; the key is the API's sort value.
var listSorts = []struct{ Key, Label string }{
	{"", "updated"},
	{"created", "created"},
	{"viewed", "last viewed"},
	{"views", "views"},
	{"views30", "views in 30 days"},
	{"size", "page size"},
	{"disk", "total disk size"},
	{"title", "title A-Z"},
	{"expires", "expires soonest"},
}

// list handles GET /: active pages with q, tag and account filters.
func (g *Gallery) list(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := url.Values{"limit": {"200"}}
	for _, k := range []string{"q", "tag", "account"} {
		if v := strings.TrimSpace(q.Get(k)); v != "" {
			f.Set(k, v)
		}
	}
	for _, s := range listSorts {
		if s.Key != "" && s.Key == q.Get("sort") {
			f.Set("sort", s.Key)
		}
	}
	if v := q.Get("cursor"); v != "" {
		f.Set("cursor", v)
	}
	var res struct {
		Pages      []pageView `json:"pages"`
		NextCursor *string    `json:"next_cursor"`
	}
	if err := g.api(r, "/api/v1/pages?"+f.Encode(), &res); err != nil {
		g.fail(w, err)
		return
	}
	toks, err := g.tokenList(r)
	if err != nil {
		g.fail(w, err)
		return
	}
	accounts := []string{"owner"}
	for _, t := range toks {
		accounts = append(accounts, t.Label)
	}
	g.render(w, http.StatusOK, "list", map[string]any{
		"Nav": "pages", "Pages": res.Pages, "Accounts": accounts,
		"Q": f.Get("q"), "Tag": f.Get("tag"), "Account": f.Get("account"), "Sort": f.Get("sort"), "Sorts": listSorts,
		"Next": nextURL("/", f, res.NextCursor),
	})
}

// details handles GET /details/{slug}.
func (g *Gallery) details(w http.ResponseWriter, r *http.Request) {
	base := "/api/v1/pages/" + url.PathEscape(r.PathValue("slug"))
	var p pageView
	if err := g.api(r, base, &p); err != nil {
		g.fail(w, err)
		return
	}
	var vs struct {
		Versions []versionView `json:"versions"`
	}
	if err := g.api(r, base+"/versions", &vs); err != nil {
		g.fail(w, err)
		return
	}
	var data struct {
		Items []dataView `json:"items"`
	}
	if err := g.api(r, base+"/data", &data); err != nil {
		g.fail(w, err)
		return
	}
	var files struct {
		Files []fileView `json:"files"`
	}
	if err := g.api(r, base+"/files", &files); err != nil {
		g.fail(w, err)
		return
	}
	hist, err := g.auditList(r, url.Values{"slug": {p.Slug}, "limit": {"50"}})
	if err != nil {
		g.fail(w, err)
		return
	}
	g.render(w, http.StatusOK, "details", map[string]any{"Nav": "pages", "P": p, "Versions": vs.Versions, "Data": data.Items, "Files": files.Files, "History": hist.Entries})
}

// auditView is one audit log entry (D52).
type auditView struct {
	ID      int64  `json:"id"`
	At      string `json:"at"`
	Actor   string `json:"actor"`
	Action  string `json:"action"`
	Slug    string `json:"slug"`
	Summary string `json:"summary"`
}

type auditPage struct {
	Entries    []auditView `json:"entries"`
	NextBefore *int64      `json:"next_before"`
}

func (g *Gallery) auditList(r *http.Request, f url.Values) (auditPage, error) {
	var out auditPage
	err := g.api(r, "/api/v1/audit?"+f.Encode(), &out)
	return out, err
}

// audit handles GET /audit: every change, newest first, 100 per page.
func (g *Gallery) audit(w http.ResponseWriter, r *http.Request) {
	f := url.Values{"limit": {"100"}}
	if v := r.URL.Query().Get("before"); v != "" {
		f.Set("before", v)
	}
	res, err := g.auditList(r, f)
	if err != nil {
		g.fail(w, err)
		return
	}
	next := ""
	if res.NextBefore != nil {
		next = "/audit?before=" + strconv.FormatInt(*res.NextBefore, 10)
	}
	g.render(w, http.StatusOK, "audit", map[string]any{"Nav": "audit", "Entries": res.Entries, "Next": next})
}

// secretView is the metadata of a proxy secret (never the value).
type secretView struct {
	Name           string   `json:"name"`
	UpstreamBase   string   `json:"upstream_base"`
	InjectKind     string   `json:"inject_kind"`
	InjectName     string   `json:"inject_name"`
	InjectTemplate string   `json:"inject_template"`
	RatePerMin     int      `json:"rate_per_min"`
	Pages          []string `json:"pages"`
}

// secrets handles GET /secrets.
func (g *Gallery) secrets(w http.ResponseWriter, r *http.Request) {
	var list struct {
		Secrets []secretView `json:"secrets"`
	}
	if err := g.api(r, "/api/v1/secrets", &list); err != nil {
		g.fail(w, err)
		return
	}
	var pages struct {
		Pages []pageView `json:"pages"`
	}
	if err := g.api(r, "/api/v1/pages?limit=200", &pages); err != nil {
		g.fail(w, err)
		return
	}
	g.render(w, http.StatusOK, "secrets", map[string]any{"Nav": "secrets", "Secrets": list.Secrets, "Pages": pages.Pages})
}

// dataView is one key of the page data store (M7).
type dataView struct {
	Key       string          `json:"key"`
	Value     json.RawMessage `json:"value"`
	UpdatedAt string          `json:"updated_at"`
}

// review handles GET /review/{slug}[?v=n]: redirects to the framed page with
// the comments panel open.
func (g *Gallery) review(w http.ResponseWriter, r *http.Request) {
	to := "/page/" + url.PathEscape(r.PathValue("slug")) + "?comments=1"
	if n, err := strconv.ParseInt(r.URL.Query().Get("v"), 10, 64); err == nil && n >= 1 {
		to += "&v=" + strconv.FormatInt(n, 10)
	}
	http.Redirect(w, r, to, http.StatusFound)
}

// compare handles GET /compare/{slug}?a=&b=: the details form (no script
// needed) redirects to the compare view `/page/<slug>@a~b`.
func (g *Gallery) compare(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	a, errA := strconv.ParseInt(q.Get("a"), 10, 64)
	b, errB := strconv.ParseInt(q.Get("b"), 10, 64)
	if errA != nil || errB != nil || a < 1 || b < 1 {
		http.Error(w, "a and b must be version numbers", http.StatusBadRequest)
		return
	}
	http.Redirect(w, r, "/page/"+url.PathEscape(r.PathValue("slug"))+"@"+strconv.FormatInt(a, 10)+"~"+strconv.FormatInt(b, 10), http.StatusFound)
}

// trash handles GET /trash.
func (g *Gallery) trash(w http.ResponseWriter, r *http.Request) {
	f := url.Values{"state": {"trash"}, "limit": {"200"}}
	if v := r.URL.Query().Get("cursor"); v != "" {
		f.Set("cursor", v)
	}
	var res struct {
		Pages      []pageView `json:"pages"`
		NextCursor *string    `json:"next_cursor"`
	}
	if err := g.api(r, "/api/v1/pages?"+f.Encode(), &res); err != nil {
		g.fail(w, err)
		return
	}
	g.render(w, http.StatusOK, "trash", map[string]any{"Nav": "trash", "Pages": res.Pages, "Next": nextURL("/trash", nil, res.NextCursor)})
}

// nextURL builds the "Next" link: the current filters plus the API cursor.
func nextURL(path string, f url.Values, cursor *string) string {
	if cursor == nil {
		return ""
	}
	v := url.Values{}
	for _, k := range []string{"q", "tag", "account", "sort"} {
		if s := f.Get(k); s != "" {
			v.Set(k, s)
		}
	}
	v.Set("cursor", *cursor)
	return path + "?" + v.Encode()
}

// tokens handles GET /tokens.
func (g *Gallery) tokens(w http.ResponseWriter, r *http.Request) {
	toks, err := g.tokenList(r)
	if err != nil {
		g.fail(w, err)
		return
	}
	g.render(w, http.StatusOK, "tokens", map[string]any{"Nav": "tokens", "Tokens": toks})
}
