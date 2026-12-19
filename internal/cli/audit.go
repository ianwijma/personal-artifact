package cli

import (
	"flag"
	"fmt"
	"net/url"
	"strconv"
)

// audit handles `pa audit [<slug>] [--limit n]` (D52): the change log, newest first.
func (a *app) audit(args []string) error {
	limit := 50
	pos, err := a.parse("audit", args, func(fs *flag.FlagSet) { fs.IntVar(&limit, "limit", 50, "") })
	if err != nil {
		return err
	}
	if len(pos) > 1 {
		return usageErr("expected at most 1 argument, got %d", len(pos))
	}
	if limit < 1 {
		return usageErr("--limit must be a positive number")
	}
	if err := a.ready(); err != nil {
		return err
	}
	q := url.Values{"limit": {strconv.Itoa(limit)}}
	if len(pos) == 1 {
		q.Set("slug", pos[0])
	}
	m, err := a.callJSON("GET", "/api/v1/audit?"+q.Encode(), nil)
	if err != nil {
		return err
	}
	return a.done(m, func() {
		entries, _ := m["entries"].([]any)
		if len(entries) == 0 && !a.quiet {
			fmt.Fprintln(a.stderr, "no entries")
		}
		for _, e := range entries {
			em, ok := e.(map[string]any)
			if !ok {
				continue
			}
			slug := a.str(em, "slug")
			if slug == "" {
				slug = "-"
			}
			fmt.Fprintf(a.stdout, "%s  %-14s %-16s %-10s %s\n", a.str(em, "at"), a.str(em, "actor"), a.str(em, "action"), slug, a.str(em, "summary"))
		}
	})
}
