// Package cli implements the client commands of the pa binary.
package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Usage is the help text of the whole binary.
const Usage = `usage: pa [--server URL] [--token T] [--json] [-q] <command> [args]

server commands:
  version   print the version
  serve     run the server
  admin     server administration (tokens, password hash)

client commands:
  login --server URL          read a token from stdin, check it, save config
  whoami
  publish <file|dir> [--id id] [--title t] [--tag x]... [--expire 7d|date|never]
                     [--share mode] [--password-stdin]
                     [--allow data,files|none] [--file-mb N] [--page-mb N]
  list [--q] [--tag] [--account] [--trash] [--limit]
  info <slug>
  versions <slug>
  rollback <slug> --to N
  pull <slug> [--version N] [--out dir] [--force]
  share <slug> --private | --link [--rotate] [--expire 7d|date|never] | --password-stdin | --public
                  [--comments on|off]
  stats <slug> [--days 30]
  comments <slug> [--state open|resolved|all] [--since RFC3339]
  comments add <slug> --body-stdin | reply <id> --body-stdin
  comments resolve <id> | reopen <id> | rm <id>
  expire <slug> <7d|date|never>
  tag <slug> [--add x]... [--rm y]...
  open <slug> [-v N]
  compare <slug> <a> <b> [--open]
  export <slug> [--version N]
  data <slug> list [--prefix p] | get <key> | set <key> --value-stdin | rm <key> | clear
  files <slug> list | get <name>... [--all] [--out dir] [--force] | put <file> [--name n]
               | rm <name> | clear | limit [--file-mb N|default] [--page-mb N|default]
  allow <slug> [data] [files] | none   server features the page may use (off by default)
  secret list | set <name> --upstream URL (--header "Name: tmpl" | --query name)
                [--rate N] --value-stdin | rm <name> | attach <name> <slug> | detach <name> <slug>
  audit [<slug>] [--limit 50]  log of every change (settings, versions, sharing), newest first
  rm <slug>
  restore <slug>
  purge <slug>

env: PA_SERVER, PA_TOKEN. Config: $XDG_CONFIG_HOME/pa/config.json
exit codes: 0 ok, 1 internal, 2 usage, 3 auth, 4 not found, 5 conflict, 6 invalid, 7 unreachable
`

// backoff is the base delay between retries (doubled each try).
var backoff = 500 * time.Millisecond

// cliErr is a failure with its exit code and machine readable code.
type cliErr struct {
	Exit int
	Code string
	Msg  string
}

func (e *cliErr) Error() string { return e.Msg }

func usageErr(format string, a ...any) *cliErr {
	return &cliErr{2, "usage", fmt.Sprintf(format, a...)}
}

var errHelp = errors.New("help")

type app struct {
	server, token string
	json, quiet   bool
	stdin         io.Reader
	stdout        io.Writer
	stderr        io.Writer
	getenv        func(string) string
	publishID     bool // publish carries --id: safe to retry on a lost reply
}

type fileConfig struct {
	Server string `json:"server"`
	Token  string `json:"token"`
}

// Run executes a client command and returns the process exit code.
func Run(args []string, stdin io.Reader, stdout, stderr io.Writer, getenv func(string) string) int {
	if getenv == nil {
		getenv = func(string) string { return "" }
	}
	a := &app{stdin: stdin, stdout: stdout, stderr: stderr, getenv: getenv}
	err := a.run(args)
	if err == nil {
		return 0
	}
	if errors.Is(err, errHelp) {
		fmt.Fprint(stdout, Usage)
		return 0
	}
	var ce *cliErr
	if !errors.As(err, &ce) {
		ce = &cliErr{1, "internal", err.Error()}
	}
	if a.json || hasArg(args, "--json") {
		a.emit(map[string]any{"error": map[string]any{"code": ce.Code, "message": ce.Msg}})
	} else {
		fmt.Fprintln(stderr, "error:", ce.Msg)
	}
	return ce.Exit
}

func hasArg(args []string, s string) bool {
	for _, x := range args {
		if x == s {
			return true
		}
	}
	return false
}

type handler func(a *app, args []string) error

var commands map[string]handler

func init() {
	commands = map[string]handler{
		"login": (*app).login, "whoami": (*app).whoami, "publish": (*app).publish,
		"list": (*app).list, "info": (*app).info, "versions": (*app).versions,
		"rollback": (*app).rollback, "pull": (*app).pull, "share": (*app).share,
		"expire": (*app).expire, "tag": (*app).tag, "open": (*app).open,
		"rm": (*app).rm, "restore": (*app).restore, "purge": (*app).purge,
		"stats": (*app).stats, "comments": (*app).comments,
		"compare": (*app).compare, "export": (*app).export,
		"data": (*app).data, "secret": (*app).secret,
		"files": (*app).files, "allow": (*app).allow, "audit": (*app).audit,
	}
}

func (a *app) run(args []string) error {
	fs := a.flagSet("pa")
	if err := fs.Parse(args); err != nil {
		return flagErr(err)
	}
	rest := fs.Args()
	if len(rest) == 0 {
		return usageErr("missing command (try pa --help)")
	}
	if rest[0] == "help" {
		return errHelp
	}
	h, ok := commands[rest[0]]
	if !ok {
		return usageErr("unknown command %q (try pa --help)", rest[0])
	}
	return h(a, rest[1:])
}

func flagErr(err error) error {
	if errors.Is(err, flag.ErrHelp) {
		return errHelp
	}
	return usageErr("%s", err)
}

// flagSet returns a flag set holding the global flags.
func (a *app) flagSet(name string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&a.server, "server", a.server, "")
	fs.StringVar(&a.token, "token", a.token, "")
	fs.BoolVar(&a.json, "json", a.json, "")
	if name != "list" { // list has its own --q (search); use --quiet there
		fs.BoolVar(&a.quiet, "q", a.quiet, "")
	}
	fs.BoolVar(&a.quiet, "quiet", a.quiet, "")
	return fs
}

type stringList []string

func (s *stringList) String() string     { return strings.Join(*s, ",") }
func (s *stringList) Set(v string) error { *s = append(*s, v); return nil }

// parse parses command flags (before or after positionals), resolves the
// server and token (flag > env > file) and returns the positionals.
func (a *app) parse(name string, args []string, define func(fs *flag.FlagSet)) ([]string, error) {
	fs := a.flagSet(name)
	if define != nil {
		define(fs)
	}
	var pos []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, flagErr(err)
		}
		rest := fs.Args()
		if len(rest) == 0 {
			break
		}
		pos = append(pos, rest[0])
		args = rest[1:]
	}
	var fc fileConfig
	if b, err := os.ReadFile(a.configPath()); err == nil {
		_ = json.Unmarshal(b, &fc)
	}
	if a.server == "" {
		a.server = a.getenv("PA_SERVER")
	}
	if a.server == "" {
		a.server = fc.Server
	}
	if a.token == "" {
		a.token = a.getenv("PA_TOKEN")
	}
	if a.token == "" {
		a.token = fc.Token
	}
	a.server = strings.TrimRight(a.server, "/")
	return pos, nil
}

func (a *app) configPath() string {
	dir := a.getenv("XDG_CONFIG_HOME")
	if dir == "" {
		dir = filepath.Join(a.getenv("HOME"), ".config")
	}
	return filepath.Join(dir, "pa", "config.json")
}

func (a *app) saveConfig() error {
	p := a.configPath()
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(fileConfig{Server: a.server, Token: a.token}, "", "  ")
	if err := os.WriteFile(p, b, 0o600); err != nil {
		return err
	}
	return os.Chmod(p, 0o600)
}

// emit writes one JSON object to stdout.
func (a *app) emit(v any) {
	b, _ := json.Marshal(v)
	fmt.Fprintln(a.stdout, string(b))
}

// need checks that a server and token are configured.
func (a *app) need(slugs int, pos []string) error {
	if len(pos) != slugs {
		return usageErr("expected %d argument(s), got %d", slugs, len(pos))
	}
	return a.ready()
}

func (a *app) ready() error {
	if a.server == "" {
		return usageErr("no server: use --server, PA_SERVER or pa login")
	}
	if !strings.HasPrefix(a.server, "http://") && !strings.HasPrefix(a.server, "https://") {
		return usageErr("server must start with http:// or https://")
	}
	if a.token == "" {
		return &cliErr{3, "unauthorized", "no token: use --token, PA_TOKEN or pa login"}
	}
	return nil
}

type resp struct {
	status int
	hdr    http.Header
	body   []byte
}

var httpClient = &http.Client{Timeout: 5 * time.Minute}

// call performs a request with retries (network error, 429, 502-504).
func (a *app) call(method, path string, body []byte, ctype string) (*resp, error) {
	var last *cliErr
	// Only GET and an update-publish (with --id; idempotent by manifest hash) may
	// be retried after a lost or gateway-error reply; a create (no id) and other
	// methods retry only on 429.
	idem := method == "GET" || (path == "/api/v1/publish" && a.publishID)
	for try := 0; try < 3; try++ {
		if try > 0 {
			time.Sleep(backoff << (try - 1))
		}
		var rd io.Reader
		if body != nil {
			rd = bytes.NewReader(body)
		}
		req, err := http.NewRequest(method, a.server+path, rd)
		if err != nil {
			return nil, usageErr("bad request: %s", err)
		}
		req.Header.Set("Authorization", "Bearer "+a.token)
		if ctype != "" {
			req.Header.Set("Content-Type", ctype)
		}
		res, err := httpClient.Do(req)
		if err != nil {
			last = &cliErr{7, "unreachable", "cannot reach server: " + err.Error()}
			if !idem {
				return nil, last
			}
			continue
		}
		b, rerr := io.ReadAll(res.Body)
		res.Body.Close()
		if rerr != nil {
			last = &cliErr{7, "unreachable", "reading response: " + rerr.Error()}
			if !idem {
				return nil, last
			}
			continue
		}
		r := &resp{status: res.StatusCode, hdr: res.Header, body: b}
		if res.StatusCode < 400 {
			return r, nil
		}
		last = apiError(r)
		switch res.StatusCode {
		case 429:
			continue
		case 502, 503, 504:
			if idem {
				continue
			}
		}
		return nil, last
	}
	return nil, last
}

func apiError(r *resp) *cliErr {
	var e struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	_ = json.Unmarshal(r.body, &e)
	exit := 1
	code := "internal"
	switch {
	case r.status == 401 || r.status == 403:
		exit, code = 3, "unauthorized"
	case r.status == 404:
		exit, code = 4, "not_found"
	case r.status == 409:
		exit, code = 5, "conflict"
	case r.status == 400 || r.status == 413 || r.status == 422:
		exit, code = 6, "invalid"
	case r.status == 429 || r.status == 502 || r.status == 503 || r.status == 504:
		exit, code = 7, "unreachable"
	}
	if e.Error.Code != "" {
		code = e.Error.Code
	}
	msg := e.Error.Message
	if msg == "" {
		msg = fmt.Sprintf("server returned HTTP %d", r.status)
	}
	return &cliErr{exit, code, msg}
}

// callJSON performs a request and decodes the JSON object answer.
func (a *app) callJSON(method, path string, v any) (map[string]any, error) {
	var body []byte
	ctype := ""
	if v != nil {
		body, _ = json.Marshal(v)
		ctype = "application/json"
	}
	r, err := a.call(method, path, body, ctype)
	if err != nil {
		return nil, err
	}
	return decodeObj(r.body)
}

func decodeObj(b []byte) (map[string]any, error) {
	m := map[string]any{}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	if err := dec.Decode(&m); err != nil {
		return nil, &cliErr{1, "internal", "server sent invalid JSON"}
	}
	return m, nil
}
