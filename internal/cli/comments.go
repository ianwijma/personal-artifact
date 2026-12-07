package cli

import (
	"flag"
	"fmt"
	"net/url"
	"strconv"
)

// comments handles `pa comments <slug> [--state s] [--since t]` and the
// subcommands add, reply, resolve, reopen and rm (spec section 10).
func (a *app) comments(args []string) error {
	if len(args) > 0 {
		switch args[0] {
		case "add", "reply":
			return a.commentPost(args[0], args[1:])
		case "resolve", "reopen":
			return a.commentState(args[0], args[1:])
		case "rm":
			return a.commentRm(args[1:])
		}
	}
	var state, since string
	pos, err := a.parse("comments", args, func(fs *flag.FlagSet) {
		fs.StringVar(&state, "state", "", "")
		fs.StringVar(&since, "since", "", "")
	})
	if err != nil {
		return err
	}
	if err := a.need(1, pos); err != nil {
		return err
	}
	switch state {
	case "", "open", "resolved", "all":
	default:
		return usageErr("--state must be open, resolved or all")
	}
	v := url.Values{}
	if state != "" {
		v.Set("state", state)
	}
	if since != "" {
		v.Set("since", since)
	}
	path := pagePath(pos[0]) + "/comments"
	if len(v) > 0 {
		path += "?" + v.Encode()
	}
	m, err := a.callJSON("GET", path, nil)
	if err != nil {
		return err
	}
	return a.done(m, func() {
		list, _ := m["comments"].([]any)
		for _, c := range list {
			cm, ok := c.(map[string]any)
			if !ok {
				continue
			}
			where := "page"
			if q := a.str(cm, "quote"); q != "" {
				where = strconv.Quote(q)
			}
			parent := ""
			if p := a.str(cm, "parent_id"); p != "" {
				parent = " reply-to #" + p
			}
			fmt.Fprintf(a.stdout, "#%s%s [%s] v%s %s (%s) on %s: %s\n", a.str(cm, "id"), parent, a.str(cm, "state"),
				a.str(cm, "version"), a.str(cm, "author_label"), a.str(cm, "author_kind"), where, a.str(cm, "body"))
		}
	})
}

// commentPost handles `add <slug>` and `reply <id>`; the body comes from stdin.
func (a *app) commentPost(sub string, args []string) error {
	var stdin bool
	pos, err := a.parse("comments "+sub, args, func(fs *flag.FlagSet) { fs.BoolVar(&stdin, "body-stdin", false, "") })
	if err != nil {
		return err
	}
	if err := a.need(1, pos); err != nil {
		return err
	}
	if !stdin {
		return usageErr("--body-stdin is required (the text is read from stdin)")
	}
	text, err := a.readStdin()
	if err != nil {
		return err
	}
	var path string
	body := map[string]any{"body": text}
	if sub == "add" {
		path = pagePath(pos[0]) + "/comments"
	} else {
		id, err := parseID(pos[0])
		if err != nil {
			return err
		}
		// A reply needs the page slug: look the parent up through the comment id.
		slug, err := a.pageOfComment(id)
		if err != nil {
			return err
		}
		path = pagePath(slug) + "/comments"
		body["parent_id"] = id
	}
	m, err := a.callJSON("POST", path, body)
	if err != nil {
		return err
	}
	return a.done(m, func() { fmt.Fprintf(a.stdout, "#%s\n", a.str(m, "id")) })
}

func (a *app) commentState(sub string, args []string) error {
	pos, err := a.parse("comments "+sub, args, nil)
	if err != nil {
		return err
	}
	if err := a.need(1, pos); err != nil {
		return err
	}
	id, err := parseID(pos[0])
	if err != nil {
		return err
	}
	state := "resolved"
	if sub == "reopen" {
		state = "open"
	}
	m, err := a.callJSON("PATCH", "/api/v1/comments/"+strconv.FormatInt(id, 10), map[string]any{"state": state})
	if err != nil {
		return err
	}
	return a.done(m, func() { fmt.Fprintf(a.stdout, "#%d %s\n", id, state) })
}

func (a *app) commentRm(args []string) error {
	pos, err := a.parse("comments rm", args, nil)
	if err != nil {
		return err
	}
	if err := a.need(1, pos); err != nil {
		return err
	}
	id, err := parseID(pos[0])
	if err != nil {
		return err
	}
	if _, err := a.call("DELETE", "/api/v1/comments/"+strconv.FormatInt(id, 10), nil, ""); err != nil {
		return err
	}
	return a.done(map[string]any{"id": id, "deleted": true}, func() { fmt.Fprintf(a.stdout, "deleted #%d\n", id) })
}

// pageOfComment returns the slug of the page a comment belongs to.
func (a *app) pageOfComment(id int64) (string, error) {
	m, err := a.callJSON("GET", "/api/v1/comments/"+strconv.FormatInt(id, 10), nil)
	if err != nil {
		return "", err
	}
	return a.str(m, "slug"), nil
}

func parseID(s string) (int64, error) {
	id, err := strconv.ParseInt(s, 10, 64)
	if err != nil || id < 1 {
		return 0, usageErr("comment id must be a positive number, got %q", s)
	}
	return id, nil
}
