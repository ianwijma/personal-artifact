package cli

import (
	"bytes"
	"flag"
	"fmt"
	"mime/multipart"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
)

func (a *app) readStdin() (string, error) {
	b := new(bytes.Buffer)
	if a.stdin != nil {
		if _, err := b.ReadFrom(a.stdin); err != nil {
			return "", err
		}
	}
	s := strings.TrimRight(b.String(), "\r\n")
	if s == "" {
		return "", usageErr("expected a value on stdin")
	}
	return s, nil
}

func (a *app) str(m map[string]any, k string) string {
	if v, ok := m[k]; ok && v != nil {
		if l, ok := v.([]any); ok {
			parts := make([]string, len(l))
			for i, x := range l {
				parts[i] = fmt.Sprint(x)
			}
			return strings.Join(parts, ",")
		}
		if f, ok := v.(float64); ok {
			return strconv.FormatFloat(f, 'f', -1, 64)
		}
		return fmt.Sprint(v)
	}
	return ""
}

// kv prints "key: value" lines for the keys that are set.
func (a *app) kv(m map[string]any, keys ...string) {
	for _, k := range keys {
		if s := a.str(m, k); s != "" {
			fmt.Fprintf(a.stdout, "%s: %s\n", k, s)
		}
	}
}

// done prints a result: JSON object, or human text from show.
func (a *app) done(m map[string]any, show func()) error {
	if a.json {
		a.emit(m)
	} else if show != nil {
		show()
	}
	return nil
}

func (a *app) showPage(m map[string]any) func() {
	return func() {
		a.kv(m, "slug", "url", "secret_url", "title", "share_mode", "version", "tags", "expires_at", "trashed_at", "account", "size_bytes", "versions_bytes", "allow")
		if f, ok := m["files"].(map[string]any); ok {
			fmt.Fprintf(a.stdout, "files: %s stored, %s bytes (max %s MB per file, %s MB per page)\n",
				a.str(f, "count"), a.str(f, "bytes"), a.str(f, "max_file_mb"), a.str(f, "max_page_mb"))
		}
	}
}

func pagePath(slug string) string { return "/api/v1/pages/" + url.PathEscape(slug) }

func (a *app) login(args []string) error {
	if _, err := a.parse("login", args, nil); err != nil {
		return err
	}
	tok, err := a.readStdin()
	if err != nil {
		return err
	}
	a.token = tok
	if err := a.ready(); err != nil {
		return err
	}
	m, err := a.callJSON("GET", "/api/v1/whoami", nil)
	if err != nil {
		return err
	}
	if err := a.saveConfig(); err != nil {
		return fmt.Errorf("save config: %w", err)
	}
	out := map[string]any{"server": a.server, "token_label": m["token_label"]}
	return a.done(out, func() {
		fmt.Fprintf(a.stdout, "logged in to %s as %s\n", a.server, a.str(m, "token_label"))
	})
}

func (a *app) whoami(args []string) error {
	pos, err := a.parse("whoami", args, nil)
	if err != nil {
		return err
	}
	if err := a.need(0, pos); err != nil {
		return err
	}
	m, err := a.callJSON("GET", "/api/v1/whoami", nil)
	if err != nil {
		return err
	}
	out := map[string]any{"server": a.server, "token_label": m["token_label"]}
	return a.done(out, func() { fmt.Fprintf(a.stdout, "%s as %s\n", a.server, a.str(m, "token_label")) })
}

func (a *app) publish(args []string) error {
	var id, title, expire, share, fileMB, pageMB string
	var tags, allow stringList
	var pwStdin, slugSet bool
	pos, err := a.parse("publish", args, func(fs *flag.FlagSet) {
		fs.Var(&allow, "allow", "")
		fs.StringVar(&fileMB, "file-mb", "", "")
		fs.StringVar(&pageMB, "page-mb", "", "")
		fs.StringVar(&id, "id", "", "")
		fs.Func("slug", "", func(string) error { slugSet = true; return nil })
		fs.StringVar(&title, "title", "", "")
		fs.Var(&tags, "tag", "")
		fs.StringVar(&expire, "expire", "", "")
		fs.StringVar(&share, "share", "", "")
		fs.BoolVar(&pwStdin, "password-stdin", false, "")
	})
	if err != nil {
		return err
	}
	if err := a.need(1, pos); err != nil {
		return err
	}
	if slugSet {
		return usageErr("--slug is gone: the server gives the page ID; to update a page pass --id <id>")
	}
	meta := map[string]any{}
	if id != "" {
		meta["id"] = id
	}
	if title != "" {
		meta["title"] = title
	}
	if len(tags) > 0 {
		meta["tags"] = []string(tags)
	}
	if expire != "" {
		meta["expire"] = expire
	}
	if share != "" {
		meta["share"] = share
	}
	if len(allow) > 0 {
		list, err := allowList(allow)
		if err != nil {
			return err
		}
		meta["allow"] = list
	}
	for flagName, f := range map[string][2]string{"--file-mb": {"files_max_file_mb", fileMB}, "--page-mb": {"files_max_page_mb", pageMB}} {
		if f[1] == "" {
			continue
		}
		v, err := limitArg(flagName, f[1])
		if err != nil {
			return err
		}
		meta[f[0]] = v
	}
	if pwStdin {
		pw, err := a.readStdin()
		if err != nil {
			return err
		}
		meta["password"] = pw
	}
	archive, err := pack(pos[0])
	if err != nil {
		return err
	}
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	mb, _ := jsonBytes(meta)
	_ = mw.WriteField("meta", string(mb))
	fw, _ := mw.CreateFormFile("archive", "archive.tar.gz")
	_, _ = fw.Write(archive)
	_ = mw.Close()
	a.publishID = id != ""
	r, err := a.call("POST", "/api/v1/publish", buf.Bytes(), mw.FormDataContentType())
	if err != nil {
		return err
	}
	m, err := decodeObj(r.body)
	if err != nil {
		return err
	}
	if !a.json && !a.quiet {
		if ws, ok := m["warnings"].([]any); ok {
			for _, w := range ws {
				fmt.Fprintln(a.stderr, "warning:", w)
			}
		}
	}
	return a.done(m, func() {
		u := a.str(m, "secret_url")
		if u == "" {
			u = a.str(m, "url")
		}
		fmt.Fprintln(a.stdout, u)
	})
}

func (a *app) list(args []string) error {
	var q, tag, account string
	var trash bool
	var limit int
	pos, err := a.parse("list", args, func(fs *flag.FlagSet) {
		fs.StringVar(&q, "q", "", "")
		fs.StringVar(&tag, "tag", "", "")
		fs.StringVar(&account, "account", "", "")
		fs.BoolVar(&trash, "trash", false, "")
		fs.IntVar(&limit, "limit", 0, "")
	})
	if err != nil {
		return err
	}
	if err := a.need(0, pos); err != nil {
		return err
	}
	v := url.Values{}
	for k, s := range map[string]string{"q": q, "tag": tag, "account": account} {
		if s != "" {
			v.Set(k, s)
		}
	}
	if trash {
		v.Set("state", "trash")
	}
	if limit > 0 {
		v.Set("limit", strconv.Itoa(limit))
	}
	path := "/api/v1/pages"
	if len(v) > 0 {
		path += "?" + v.Encode()
	}
	m, err := a.callJSON("GET", path, nil)
	if err != nil {
		return err
	}
	return a.done(m, func() {
		pages, _ := m["pages"].([]any)
		for _, p := range pages {
			if pm, ok := p.(map[string]any); ok {
				fmt.Fprintf(a.stdout, "%s\t%s\tv%s\t%s\n", a.str(pm, "slug"), a.str(pm, "share_mode"), a.str(pm, "version"), a.str(pm, "title"))
			}
		}
	})
}

// slugCall runs a command that takes one slug and makes one JSON request.
func (a *app) slugCall(name string, args []string, method, suffix string, show func(m map[string]any) func()) error {
	pos, err := a.parse(name, args, nil)
	if err != nil {
		return err
	}
	if err := a.need(1, pos); err != nil {
		return err
	}
	m, err := a.callJSON(method, pagePath(pos[0])+suffix, nil)
	if err != nil {
		return err
	}
	return a.done(m, show(m))
}

func (a *app) info(args []string) error {
	return a.slugCall("info", args, "GET", "", a.showPage)
}

func (a *app) rm(args []string) error {
	return a.slugCall("rm", args, "DELETE", "", a.showPage)
}

func (a *app) restore(args []string) error {
	return a.slugCall("restore", args, "POST", "/restore", a.showPage)
}

func (a *app) versions(args []string) error {
	return a.slugCall("versions", args, "GET", "/versions", func(m map[string]any) func() {
		return func() {
			vs, _ := m["versions"].([]any)
			for _, v := range vs {
				if vm, ok := v.(map[string]any); ok {
					cur := ""
					if vm["current"] == true {
						cur = "\tcurrent"
					}
					fmt.Fprintf(a.stdout, "v%s\t%s\t%s\t%s bytes%s\n", a.str(vm, "number"), a.str(vm, "created_at"), a.str(vm, "account"), a.str(vm, "size_bytes"), cur)
				}
			}
		}
	})
}

func (a *app) rollback(args []string) error {
	var to int64
	pos, err := a.parse("rollback", args, func(fs *flag.FlagSet) { fs.Int64Var(&to, "to", 0, "") })
	if err != nil {
		return err
	}
	if err := a.need(1, pos); err != nil {
		return err
	}
	if to < 1 {
		return usageErr("--to N is required")
	}
	m, err := a.callJSON("POST", pagePath(pos[0])+"/rollback", map[string]any{"to": to})
	if err != nil {
		return err
	}
	return a.done(m, func() { fmt.Fprintf(a.stdout, "v%s created from v%d\n", a.str(m, "number"), to) })
}

func (a *app) share(args []string) error {
	var private, link, pw, public, rotate bool
	var expire, comments string
	pos, err := a.parse("share", args, func(fs *flag.FlagSet) {
		fs.StringVar(&expire, "expire", "", "")
		fs.StringVar(&comments, "comments", "", "")
		fs.BoolVar(&private, "private", false, "")
		fs.BoolVar(&link, "link", false, "")
		fs.BoolVar(&pw, "password-stdin", false, "")
		fs.BoolVar(&public, "public", false, "")
		fs.BoolVar(&rotate, "rotate", false, "")
	})
	if err != nil {
		return err
	}
	if err := a.need(1, pos); err != nil {
		return err
	}
	n := 0
	for _, b := range []bool{private, link, pw, public} {
		if b {
			n++
		}
	}
	if comments != "" && comments != "on" && comments != "off" {
		return usageErr("--comments must be on or off")
	}
	if n > 1 || (n == 0 && comments == "") {
		return usageErr("give exactly one of --private, --link, --password-stdin, --public (or only --comments on|off)")
	}
	if rotate && !link {
		return usageErr("--rotate only applies to --link")
	}
	if expire != "" && !link {
		return usageErr("--expire only applies to --link")
	}
	body := map[string]any{}
	if comments != "" {
		body["viewer_comments"] = comments == "on"
	}
	switch {
	case n == 0: // only --comments: keep the current mode
		cur, err := a.callJSON("GET", pagePath(pos[0]), nil)
		if err != nil {
			return err
		}
		body["mode"] = a.str(cur, "share_mode")
	case private:
		body["mode"] = "private"
	case link:
		body["mode"] = "link"
		if rotate {
			body["rotate"] = true
		}
		if expire == "never" {
			body["expire"] = nil
		} else if expire != "" {
			body["expire"] = expire
		}
	case public:
		body["mode"] = "public"
	case pw:
		p, err := a.readStdin()
		if err != nil {
			return err
		}
		body["mode"], body["password"] = "password", p
	}
	m, err := a.callJSON("PUT", pagePath(pos[0])+"/share", body)
	if err != nil {
		return err
	}
	return a.done(m, func() {
		if u := a.str(m, "secret_url"); u != "" {
			fmt.Fprintln(a.stdout, u)
		} else {
			fmt.Fprintf(a.stdout, "%s: %s\n", a.str(m, "mode"), a.str(m, "url"))
		}
	})
}

// stats handles `pa stats <slug> [--days 30]`.
func (a *app) stats(args []string) error {
	days := 30
	pos, err := a.parse("stats", args, func(fs *flag.FlagSet) { fs.IntVar(&days, "days", 30, "") })
	if err != nil {
		return err
	}
	if err := a.need(1, pos); err != nil {
		return err
	}
	if days < 1 || days > 365 {
		return usageErr("--days must be 1-365")
	}
	m, err := a.callJSON("GET", pagePath(pos[0])+"/stats?days="+strconv.Itoa(days), nil)
	if err != nil {
		return err
	}
	return a.done(m, func() {
		a.kv(m, "total", "views_7d", "views_30d")
		ds, _ := m["days"].([]any)
		for _, d := range ds {
			if dm, ok := d.(map[string]any); ok {
				fmt.Fprintf(a.stdout, "%s\t%s views\t%s uniques\n", a.str(dm, "day"), a.str(dm, "views"), a.str(dm, "uniques"))
			}
		}
	})
}

func (a *app) expire(args []string) error {
	pos, err := a.parse("expire", args, nil)
	if err != nil {
		return err
	}
	if err := a.need(2, pos); err != nil {
		return err
	}
	var val any = pos[1]
	if pos[1] == "never" {
		val = nil
	}
	m, err := a.callJSON("PATCH", pagePath(pos[0]), map[string]any{"expires_at": val})
	if err != nil {
		return err
	}
	return a.done(m, a.showPage(m))
}

func (a *app) tag(args []string) error {
	var add, rm stringList
	pos, err := a.parse("tag", args, func(fs *flag.FlagSet) {
		fs.Var(&add, "add", "")
		fs.Var(&rm, "rm", "")
	})
	if err != nil {
		return err
	}
	if err := a.need(1, pos); err != nil {
		return err
	}
	cur, err := a.callJSON("GET", pagePath(pos[0]), nil)
	if err != nil {
		return err
	}
	drop := map[string]bool{}
	for _, t := range rm {
		drop[t] = true
	}
	seen := map[string]bool{}
	tags := []string{}
	have, _ := cur["tags"].([]any)
	for _, t := range have {
		s := fmt.Sprint(t)
		if !drop[s] && !seen[s] {
			seen[s] = true
			tags = append(tags, s)
		}
	}
	for _, s := range add {
		if !seen[s] {
			seen[s] = true
			tags = append(tags, s)
		}
	}
	m, err := a.callJSON("PATCH", pagePath(pos[0]), map[string]any{"tags": tags})
	if err != nil {
		return err
	}
	return a.done(m, a.showPage(m))
}

// openURL opens a URL in the browser; replaced in tests.
var openURL = func(u string) error {
	name := "xdg-open"
	if runtime.GOOS == "darwin" {
		name = "open"
	}
	return exec.Command(name, u).Start()
}

func (a *app) open(args []string) error {
	var version int
	pos, err := a.parse("open", args, func(fs *flag.FlagSet) {
		fs.IntVar(&version, "version", 0, "")
		fs.IntVar(&version, "v", 0, "")
	})
	if err != nil {
		return err
	}
	if err := a.need(1, pos); err != nil {
		return err
	}
	if version < 0 {
		return usageErr("--version must be a positive number")
	}
	m, err := a.callJSON("GET", pagePath(pos[0]), nil)
	if err != nil {
		return err
	}
	u := a.str(m, "secret_url")
	if u == "" || version > 0 {
		u = a.str(m, "url")
	}
	if version > 0 {
		u += "?v=" + strconv.Itoa(version)
	}
	if err := openURL(u); err != nil && !a.quiet {
		fmt.Fprintln(a.stderr, "no browser:", err)
	}
	return a.done(map[string]any{"url": u}, func() { fmt.Fprintln(a.stdout, u) })
}

func (a *app) purge(args []string) error {
	pos, err := a.parse("purge", args, nil)
	if err != nil {
		return err
	}
	if err := a.need(1, pos); err != nil {
		return err
	}
	if _, err := a.call("DELETE", pagePath(pos[0])+"?purge=true", nil, ""); err != nil {
		return err
	}
	return a.done(map[string]any{"slug": pos[0], "purged": true}, func() { fmt.Fprintln(a.stdout, "purged", pos[0]) })
}

var versionInName = regexp.MustCompile(`-v(\d+)\.tar\.gz`)

func (a *app) pull(args []string) error {
	var version, out string
	var force bool
	pos, err := a.parse("pull", args, func(fs *flag.FlagSet) {
		fs.StringVar(&version, "version", "", "")
		fs.StringVar(&out, "out", "", "")
		fs.BoolVar(&force, "force", false, "")
	})
	if err != nil {
		return err
	}
	if err := a.need(1, pos); err != nil {
		return err
	}
	slug := pos[0]
	if version == "" {
		version = "current"
	} else if n, err := strconv.Atoi(version); err != nil || n < 1 {
		return usageErr("--version must be a positive number")
	}
	if out == "" {
		out = "./" + slug
	}
	if ents, err := os.ReadDir(out); err == nil && len(ents) > 0 && !force {
		return usageErr("%s is not empty (use --force to overwrite)", out)
	}
	r, err := a.call("GET", pagePath(slug)+"/versions/"+version+"/archive", nil, "")
	if err != nil {
		return err
	}
	files, err := extract(r.body, out)
	if err != nil {
		return err
	}
	ver := version
	if mm := versionInName.FindStringSubmatch(r.hdr.Get("Content-Disposition")); mm != nil {
		ver = mm[1]
	}
	abs, _ := filepath.Abs(out)
	res := map[string]any{"slug": slug, "version": ver, "out": abs, "files": files}
	if n, err := strconv.Atoi(ver); err == nil {
		res["version"] = n
	}
	return a.done(res, func() { fmt.Fprintf(a.stdout, "pulled %s v%s to %s (%d files)\n", slug, ver, out, len(files)) })
}
