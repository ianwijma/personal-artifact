package cli

import (
	"encoding/json"
	"flag"
	"fmt"
	"net/url"
)

// data handles `pa data <slug> list|get <key>|set <key> --value-stdin|rm <key>|clear`.
func (a *app) data(args []string) error {
	var stdin bool
	var prefix string
	pos, err := a.parse("data", args, func(fs *flag.FlagSet) {
		fs.BoolVar(&stdin, "value-stdin", false, "")
		fs.StringVar(&prefix, "prefix", "", "")
	})
	if err != nil {
		return err
	}
	if len(pos) < 2 {
		return usageErr("usage: pa data <slug> list|get <key>|set <key> --value-stdin|rm <key>|clear")
	}
	slug, sub, rest := pos[0], pos[1], pos[2:]
	base := pagePath(slug) + "/data"
	want := map[string]int{"list": 0, "clear": 0, "get": 1, "set": 1, "rm": 1}
	n, known := want[sub]
	if !known {
		return usageErr("unknown data command %q (list, get, set, rm, clear)", sub)
	}
	if len(rest) != n {
		return usageErr("data %s takes %d key argument(s)", sub, n)
	}
	if err := a.ready(); err != nil {
		return err
	}
	var key string
	if n == 1 {
		key = url.PathEscape(rest[0])
	}
	switch sub {
	case "list":
		path := base
		if prefix != "" {
			path += "?prefix=" + url.QueryEscape(prefix)
		}
		m, err := a.callJSON("GET", path, nil)
		if err != nil {
			return err
		}
		return a.done(m, func() {
			items, _ := m["items"].([]any)
			for _, it := range items {
				im, _ := it.(map[string]any)
				v, _ := json.Marshal(im["value"])
				fmt.Fprintf(a.stdout, "%s\t%s\n", a.str(im, "key"), v)
			}
		})
	case "get":
		m, err := a.callJSON("GET", base+"/"+key, nil)
		if err != nil {
			return err
		}
		return a.done(m, func() {
			v, _ := json.Marshal(m["value"])
			fmt.Fprintln(a.stdout, string(v))
		})
	case "set":
		if !stdin {
			return usageErr("--value-stdin is required (the JSON value is read from stdin)")
		}
		val, err := a.readStdin()
		if err != nil {
			return err
		}
		r, err := a.call("PUT", base+"/"+key, []byte(val), "application/json")
		if err != nil {
			return err
		}
		m, err := decodeObj(r.body)
		if err != nil {
			return err
		}
		return a.done(m, func() { fmt.Fprintln(a.stdout, a.str(m, "key")) })
	case "rm":
		if _, err := a.call("DELETE", base+"/"+key, nil, ""); err != nil {
			return err
		}
		return a.done(map[string]any{"key": rest[0], "deleted": true}, func() { fmt.Fprintf(a.stdout, "deleted %s\n", rest[0]) })
	default: // clear
		if _, err := a.call("DELETE", base, nil, ""); err != nil {
			return err
		}
		return a.done(map[string]any{"slug": slug, "cleared": true}, func() { fmt.Fprintf(a.stdout, "cleared %s\n", slug) })
	}
}
