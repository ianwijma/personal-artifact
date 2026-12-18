package cli

import (
	"flag"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/ianwijma/personal-artifact/internal/ingest"
)

// fileNameRe mirrors the server's rule; a name from the server is checked
// again before it becomes a local path.
var fileNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

// allowList turns --allow values ("files", "data,files", "none") into the API list.
func allowList(vals []string) ([]string, error) {
	out := []string{}
	none := false
	for _, v := range vals {
		for _, s := range strings.Split(v, ",") {
			switch s = strings.TrimSpace(s); s {
			case "":
			case "none":
				none = true
			default:
				out = append(out, s)
			}
		}
	}
	if none && len(out) > 0 {
		return nil, usageErr("none cannot be combined with a permission")
	}
	return out, nil
}

// limitArg reads a limit value: a whole number of MB, or "default".
func limitArg(flagName, v string) (any, error) {
	if v == "default" {
		return nil, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 {
		return nil, usageErr("%s must be a whole number of MB or \"default\"", flagName)
	}
	return n, nil
}

// allow handles `pa allow <slug> [<feature>... | none]`: the server features of
// a page (data, files; D47). Without a feature it prints the current ones.
func (a *app) allow(args []string) error {
	pos, err := a.parse("allow", args, nil)
	if err != nil {
		return err
	}
	if len(pos) < 1 {
		return usageErr("usage: pa allow <slug> [<permission>... | none]")
	}
	if err := a.ready(); err != nil {
		return err
	}
	var m map[string]any
	if len(pos) == 1 {
		m, err = a.callJSON("GET", pagePath(pos[0]), nil)
	} else {
		list, lerr := allowList(pos[1:])
		if lerr != nil {
			return lerr
		}
		m, err = a.callJSON("PATCH", pagePath(pos[0]), map[string]any{"allow": list})
	}
	if err != nil {
		return err
	}
	return a.done(m, func() {
		if s := a.str(m, "allow"); s != "" {
			fmt.Fprintln(a.stdout, s)
		} else {
			fmt.Fprintln(a.stdout, "none")
		}
	})
}

// files handles `pa files <slug> list | get <name>... | put <file> | rm <name> | clear | limit`:
// the files a page stored at run time (pa.files.put in the page).
func (a *app) files(args []string) error {
	var out, name, fileMB, pageMB string
	var all, force bool
	pos, err := a.parse("files", args, func(fs *flag.FlagSet) {
		fs.StringVar(&out, "out", ".", "")
		fs.StringVar(&name, "name", "", "")
		fs.StringVar(&fileMB, "file-mb", "", "")
		fs.StringVar(&pageMB, "page-mb", "", "")
		fs.BoolVar(&all, "all", false, "")
		fs.BoolVar(&force, "force", false, "")
	})
	if err != nil {
		return err
	}
	if len(pos) < 2 {
		return usageErr("usage: pa files <slug> list | get <name>... [--all] [--out dir] [--force] | put <file> [--name n] | rm <name> | clear | limit [--file-mb N|default] [--page-mb N|default]")
	}
	slug, sub, rest := pos[0], pos[1], pos[2:]
	base := pagePath(slug) + "/files"
	if err := a.ready(); err != nil {
		return err
	}
	argc := func(n int) error {
		if len(rest) != n {
			return usageErr("files %s takes %d argument(s)", sub, n)
		}
		return nil
	}
	switch sub {
	case "list":
		if err := argc(0); err != nil {
			return err
		}
		m, err := a.callJSON("GET", base, nil)
		if err != nil {
			return err
		}
		return a.done(m, func() {
			items, _ := m["files"].([]any)
			for _, it := range items {
				im, _ := it.(map[string]any)
				fmt.Fprintf(a.stdout, "%s\t%s\t%s\t%s\n", a.str(im, "name"), a.str(im, "size"), a.str(im, "content_type"), a.str(im, "updated_at"))
			}
		})
	case "get":
		names := rest
		if all {
			if len(rest) > 0 {
				return usageErr("give file names or --all, not both")
			}
			m, err := a.callJSON("GET", base, nil)
			if err != nil {
				return err
			}
			items, _ := m["files"].([]any)
			for _, it := range items {
				im, _ := it.(map[string]any)
				names = append(names, a.str(im, "name"))
			}
		} else if len(rest) == 0 {
			return usageErr("files get needs a file name (or --all)")
		}
		for _, n := range names {
			if !fileNameRe.MatchString(n) {
				return usageErr("bad file name %q", n)
			}
			// Lstat: a link counts as existing too, also one that points nowhere.
			if _, err := os.Lstat(filepath.Join(out, n)); err == nil && !force {
				return usageErr("%s exists (use --force to overwrite)", filepath.Join(out, n))
			}
		}
		if err := os.MkdirAll(out, 0o755); err != nil {
			return err
		}
		got := []any{}
		for _, n := range names {
			r, err := a.call("GET", base+"/"+url.PathEscape(n), nil, "")
			if err != nil {
				return err
			}
			p := filepath.Join(out, n)
			if err := os.WriteFile(p, r.body, 0o644); err != nil {
				return err
			}
			abs, _ := filepath.Abs(p)
			got = append(got, map[string]any{"name": n, "path": abs, "size": len(r.body), "content_type": r.hdr.Get("Content-Type")})
		}
		return a.done(map[string]any{"slug": slug, "files": got}, func() {
			for _, g := range got {
				fmt.Fprintln(a.stdout, g.(map[string]any)["path"])
			}
		})
	case "put":
		if err := argc(1); err != nil {
			return err
		}
		b, err := os.ReadFile(rest[0])
		if err != nil {
			return usageErr("cannot read %s: %s", rest[0], err)
		}
		if name == "" {
			name = filepath.Base(rest[0])
		}
		r, err := a.call("PUT", base+"/"+url.PathEscape(name), b, ingest.ContentType(name))
		if err != nil {
			return err
		}
		m, err := decodeObj(r.body)
		if err != nil {
			return err
		}
		return a.done(m, func() { fmt.Fprintln(a.stdout, a.str(m, "name")) })
	case "rm":
		if err := argc(1); err != nil {
			return err
		}
		if _, err := a.call("DELETE", base+"/"+url.PathEscape(rest[0]), nil, ""); err != nil {
			return err
		}
		return a.done(map[string]any{"name": rest[0], "deleted": true}, func() { fmt.Fprintf(a.stdout, "deleted %s\n", rest[0]) })
	case "clear":
		if err := argc(0); err != nil {
			return err
		}
		if _, err := a.call("DELETE", base, nil, ""); err != nil {
			return err
		}
		return a.done(map[string]any{"slug": slug, "cleared": true}, func() { fmt.Fprintf(a.stdout, "cleared %s\n", slug) })
	case "limit":
		if err := argc(0); err != nil {
			return err
		}
		body := map[string]any{}
		if fileMB != "" {
			v, err := limitArg("--file-mb", fileMB)
			if err != nil {
				return err
			}
			body["files_max_file_mb"] = v
		}
		if pageMB != "" {
			v, err := limitArg("--page-mb", pageMB)
			if err != nil {
				return err
			}
			body["files_max_page_mb"] = v
		}
		var m map[string]any
		if len(body) == 0 {
			m, err = a.callJSON("GET", pagePath(slug), nil)
		} else {
			m, err = a.callJSON("PATCH", pagePath(slug), body)
		}
		if err != nil {
			return err
		}
		f, _ := m["files"].(map[string]any)
		return a.done(f, func() {
			fmt.Fprintf(a.stdout, "max %s MB per file, %s MB per page\n", a.str(f, "max_file_mb"), a.str(f, "max_page_mb"))
		})
	}
	return usageErr("unknown files command %q (list, get, put, rm, clear, limit)", sub)
}
