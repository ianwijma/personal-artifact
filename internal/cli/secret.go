package cli

import (
	"flag"
	"fmt"
	"net/url"
	"strings"
)

// secret handles `pa secret list|set|rm|attach|detach` (spec section 10).
// The value is read from stdin and never printed; the server never returns it.
func (a *app) secret(args []string) error {
	var upstream, header, query string
	var rate int
	var stdin bool
	pos, err := a.parse("secret", args, func(fs *flag.FlagSet) {
		fs.StringVar(&upstream, "upstream", "", "")
		fs.StringVar(&header, "header", "", "")
		fs.StringVar(&query, "query", "", "")
		fs.IntVar(&rate, "rate", 0, "")
		fs.BoolVar(&stdin, "value-stdin", false, "")
	})
	if err != nil {
		return err
	}
	if len(pos) == 0 {
		return usageErr("usage: pa secret list|set <name>|rm <name>|attach <name> <slug>|detach <name> <slug>")
	}
	sub, rest := pos[0], pos[1:]
	want := map[string]int{"list": 0, "set": 1, "rm": 1, "attach": 2, "detach": 2}
	n, known := want[sub]
	if !known {
		return usageErr("unknown secret command %q (list, set, rm, attach, detach)", sub)
	}
	if len(rest) != n {
		return usageErr("secret %s takes %d argument(s)", sub, n)
	}
	if err := a.ready(); err != nil {
		return err
	}
	switch sub {
	case "list":
		m, err := a.callJSON("GET", "/api/v1/secrets", nil)
		if err != nil {
			return err
		}
		return a.done(m, func() {
			list, _ := m["secrets"].([]any)
			for _, s := range list {
				sm, _ := s.(map[string]any)
				fmt.Fprintf(a.stdout, "%s\t%s\t%s %s\tpages: %s\n", a.str(sm, "name"), a.str(sm, "upstream_base"),
					a.str(sm, "inject_kind"), a.str(sm, "inject_name"), a.str(sm, "pages"))
			}
		})
	case "set":
		body := map[string]any{"upstream_base": upstream}
		switch {
		case header != "" && query != "":
			return usageErr("use --header or --query, not both")
		case header != "":
			name, tmpl, ok := strings.Cut(header, ":")
			if !ok {
				return usageErr(`--header must look like "Name: template" (use {{value}} for the secret)`)
			}
			body["inject_kind"], body["inject_name"], body["inject_template"] = "header", strings.TrimSpace(name), strings.TrimSpace(tmpl)
		case query != "":
			body["inject_kind"], body["inject_name"] = "query", query
		default:
			return usageErr("--header or --query is required")
		}
		if upstream == "" {
			return usageErr("--upstream is required")
		}
		if rate != 0 {
			body["rate_per_min"] = rate
		}
		if stdin {
			v, err := a.readStdin()
			if err != nil {
				return err
			}
			body["value"] = v
		}
		m, err := a.callJSON("PUT", "/api/v1/secrets/"+url.PathEscape(rest[0]), body)
		if err != nil {
			return err
		}
		return a.done(m, func() { fmt.Fprintln(a.stdout, a.str(m, "name")) })
	case "rm":
		if _, err := a.call("DELETE", "/api/v1/secrets/"+url.PathEscape(rest[0]), nil, ""); err != nil {
			return err
		}
		return a.done(map[string]any{"name": rest[0], "deleted": true}, func() { fmt.Fprintf(a.stdout, "deleted %s\n", rest[0]) })
	default: // attach, detach
		method := "PUT"
		if sub == "detach" {
			method = "DELETE"
		}
		m, err := a.callJSON(method, "/api/v1/secrets/"+url.PathEscape(rest[0])+"/pages/"+url.PathEscape(rest[1]), nil)
		if err != nil {
			return err
		}
		return a.done(m, func() { fmt.Fprintf(a.stdout, "%s: %s\n", a.str(m, "name"), a.str(m, "pages")) })
	}
}
