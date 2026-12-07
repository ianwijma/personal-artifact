package cli

import (
	"flag"
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

// compare handles `pa compare <slug> <a> <b> [--open]` (spec section 10).
func (a *app) compare(args []string) error {
	var open bool
	pos, err := a.parse("compare", args, func(fs *flag.FlagSet) { fs.BoolVar(&open, "open", false, "") })
	if err != nil {
		return err
	}
	if err := a.need(3, pos); err != nil {
		return err
	}
	for _, s := range pos[1:] {
		if n, err := strconv.Atoi(s); err != nil || n < 1 {
			return usageErr("versions must be positive numbers")
		}
	}
	q := url.Values{"a": {pos[1]}, "b": {pos[2]}}
	m, err := a.callJSON("GET", pagePath(pos[0])+"/compare?"+q.Encode(), nil)
	if err != nil {
		return err
	}
	if open {
		if err := openURL(a.str(m, "url")); err != nil && !a.quiet {
			fmt.Fprintln(a.stderr, "no browser:", err)
		}
	}
	return a.done(m, func() {
		fmt.Fprintf(a.stdout, "%s\n+%s -%s words\n", a.str(m, "url"), a.str(m, "added_words"), a.str(m, "removed_words"))
		files, _ := m["files"].([]any)
		for _, f := range files {
			fm, ok := f.(map[string]any)
			if !ok {
				continue
			}
			fmt.Fprintf(a.stdout, "  %-8s %s (+%s -%s)\n", a.str(fm, "status"), a.str(fm, "path"), a.str(fm, "added_words"), a.str(fm, "removed_words"))
		}
	})
}

// export handles `pa export <slug> [--version N]`: opens the print view.
func (a *app) export(args []string) error {
	var version int
	pos, err := a.parse("export", args, func(fs *flag.FlagSet) { fs.IntVar(&version, "version", 0, "") })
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
		// url ends with /page/<slug>: print is the bare /embed/ view.
		u = a.str(m, "url")
		if i := strings.LastIndex(u, "/page/"); i >= 0 {
			u = u[:i] + "/embed/" + u[i+len("/page/"):]
		}
		if version > 0 {
			u += "@" + strconv.Itoa(version)
		}
		u += "/"
	}
	u += "?_pa=print"
	if err := openURL(u); err != nil && !a.quiet {
		fmt.Fprintln(a.stderr, "no browser:", err)
	}
	return a.done(map[string]any{"url": u}, func() { fmt.Fprintln(a.stdout, u) })
}
