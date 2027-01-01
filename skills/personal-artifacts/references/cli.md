# pa CLI reference

Global flags (before or after the command): `--server URL` (env `PA_SERVER`), `--token T` (env `PA_TOKEN`), `--json`, `-q/--quiet`.
Precedence: flag > env > config file (`$XDG_CONFIG_HOME/pa/config.json`, fallback `~/.config/pa/config.json`, mode 0600).
`pa list` uses `--q` for search, so use `--quiet` there.

With `--json`: exactly one JSON object on stdout, success or error. Errors: `{"error":{"code","message"}}`.
Local error codes: `usage`, `unauthorized`, `unreachable`, `internal`, `invalid`, `not_found`, `conflict` (server codes such as `slug_trashed`, `too_large`, `invalid_archive` pass through).

## Commands

| Command | Does | `--json` output |
|---|---|---|
| `pa login --server URL` | token from stdin, checks whoami, saves config | `{server, token_label}` |
| `pa whoami` | check server and token | `{server, token_label}` |
| `pa publish <file\|dir> [--id id] [--title t] [--tag x]... [--expire 7d\|date\|never] [--share mode] [--password-stdin] [--allow data,files] [--file-mb N] [--page-mb N]` | no `--id` creates a new page (server gives the ID, in `slug`); `--id` updates that page (unknown id: exit 4); `--slug` is a usage error; tar.gz upload; skips `.git/` and `.DS_Store`; a single file is packed under its base name; `--allow` sets the page's server storage switches (`data` for `pa.data`, `files` for `pa.files`; off by default; `none` clears). It sets the whole list: on an update, name every switch the page needs (`--allow files` alone turns `data` off); without `--allow` an update keeps the list, `--file-mb`/`--page-mb` the file storage limits (see `runtime.md`) | Publish result (+ `warnings`) |
| `pa list [--q text] [--tag t] [--account a] [--trash] [--limit n]` | list pages | `{pages:[Page], next_cursor}` |
| `pa info <slug>` | one page | `Page` |
| `pa versions <slug>` | version history | `{versions:[{number, created_at, account, size_bytes, current, ...}]}` |
| `pa rollback <slug> --to N` | new version copied from N | `Version` |
| `pa pull <slug> [--version N] [--out dir] [--force]` | download source; default out `./<slug>`; refuses a non-empty dir without `--force` | `{slug, version, out, files}` |
| `pa share <slug> --private\|--link [--rotate] [--expire 7d\|date\|never]\|--password-stdin\|--public` | change share mode (exactly one); `--expire` sets or clears the secret link's expiry (link mode only) | `{mode, url, secret_url?, share_expires_at?}` |
| `pa share <slug> --comments on\|off` | let share-link viewers (link, password, public) comment; off by default. Alone it keeps the share mode; it can also be added to a mode flag | `{mode, url, secret_url?, viewer_comments}` |
| `pa comments <slug> [--state open\|resolved\|all] [--since RFC3339]` | list comments, threads flattened (`parent_id` set on replies) | `{comments:[{id, parent_id, version, author_kind, author_label, body, path, quote, state, created_at}]}` |
| `pa comments add <slug> --body-stdin` | note on the whole page (body max 10 KB, from stdin) | `Comment` |
| `pa comments reply <id> --body-stdin` | reply to a root comment | `Comment` |
| `pa comments resolve <id>` / `reopen <id>` | set the state of a root comment | `Comment` |
| `pa comments rm <id>` | delete a comment and its replies | `{id, deleted:true}` |
| `pa stats <slug> [--days 30]` | view counts (HTML page loads, owner visits included; uniques are approximate) | `{total, views_7d, views_30d, days:[{day, views, uniques}]}` |
| `pa expire <slug> <7d\|date\|never>` | set or clear expiry | `Page` |
| `pa tag <slug> [--add x]... [--rm y]...` | edit tags | `Page` |
| `pa open <slug> [-v N]` | open `/page/<slug>` (`?v=N`) in browser (prints URL if no browser) | `{url}` |
| `pa compare <slug> <a> <b> [--open]` | compare two versions: text changes of b since a (added green, removed red); `--open` opens the view in the browser | `{url, added_words, removed_words, files:[{path, status: added\|removed\|changed\|same, added_words, removed_words}]}` |
| `pa export <slug> [--version N]` | open the print view in the browser; the user picks "Save as PDF" in the print dialog. No file is written | `{url}` |
| `pa data <slug> list [--prefix p]` / `get <key>` | read the page data store (see `runtime.md`) | `{items:[{key, value, updated_at}]}` / `{key, value, updated_at}` |
| `pa data <slug> set <key> --value-stdin` | write a JSON value read from stdin | `{key, value, updated_at}` |
| `pa data <slug> rm <key>` / `clear` | delete one key / every key | `{key, deleted:true}` / `{slug, cleared:true}` |
| `pa allow <slug> [data] [files] \| none` | server storage switches of the page, off by default: `data` lets the page use `pa.data`, `files` lets it use `pa.files`. Sets the whole list (`pa allow <slug> data files` for both); no argument shows the current list | `Page` (see `allow`) |
| `pa files <slug> list` | files the page stored with `pa.files.put` | `{files:[{name, size, content_type, created_at, updated_at}], count, bytes, max_file_mb, max_page_mb, custom_file_limit, custom_page_limit}` |
| `pa files <slug> get <name>... \| --all [--out dir] [--force]` | download stored files; default out `.`; refuses to overwrite without `--force` | `{slug, files:[{name, path, size, content_type}]}` |
| `pa files <slug> put <file> [--name n]` | store a local file | `{name, size, content_type, created_at, updated_at}` |
| `pa files <slug> rm <name>` / `clear` | delete one stored file / every stored file | `{name, deleted:true}` / `{slug, cleared:true}` |
| `pa files <slug> limit [--file-mb N\|default] [--page-mb N\|default]` | show or set the storage limits of the page (server defaults: 5 MB per file, 100 MB per page) | `{count, bytes, max_file_mb, max_page_mb, custom_file_limit, custom_page_limit}` |
| `pa audit [<slug>] [--limit 50]` | log of every change, newest first: who (`web`, `token:<label>`, `system`), what (`page.share`, `page.publish`, ...) and old→new values. Use it to check when and by whom a setting changed. Never holds passwords or secret values | `{entries:[{id, at, actor, action, slug, details, summary}], next_before}` |
| `pa secret list` | proxy secrets (metadata only, the value is never returned) | `{secrets:[{name, upstream_base, inject_kind, inject_name, inject_template, rate_per_min, pages, created_at, updated_at}]}` |
| `pa secret set <name> --upstream URL --header "Name: tmpl"\|--query name [--rate N] --value-stdin` | create or update; `{{value}}` in the header template is replaced by the secret. Without `--value-stdin` on an existing secret the value is kept. The value is read from stdin only | secret metadata |
| `pa secret rm <name>` | delete | `{name, deleted:true}` |
| `pa secret attach <name> <slug>` / `detach <name> <slug>` | allow / stop a page using the secret through `pa.fetch` | `{name, pages:[...]}` |
| `pa rm <slug>` | move to trash | `Page` |
| `pa restore <slug>` | back from trash | `Page` |
| `pa purge <slug>` | delete for good (only when trashed) | `{slug, purged:true}` |
| `pa version` | CLI version | `{version, commit}` |

Server-side only: `pa serve`, `pa admin token create --label L`, `pa admin hash-password`.

## Shapes

Publish result / `Page` core fields:
`slug, url, version, created, kind (html|markdown|site), title, share_mode, secret_url?, share_expires_at?, expires_at, trashed_at, tags, account, updated_at, views_30d, views_total, last_viewed_at, size_bytes, versions_bytes, allow, files, warnings?`.
`size_bytes` is the size of the current version, `versions_bytes` the disk use of all versions together (identical files count once). `allow` is the list of server storage switches that are on (`data`, `files`). `files` is `{enabled, count, bytes, max_file_mb, max_page_mb, custom_file_limit, custom_page_limit}` for the files the page stored.
`url` is `<server>/page/<slug>` (framed view; bare content is `/embed/<slug>/`). `created:false` means no new version (exit 0); a change of only title, tags or expiry still updates the page.

Share modes: `private` (owner only), `link` (secret URL), `password`, `public`.
`--share` on publish takes one of these; `password` needs `--password-stdin`.
Share and password on publish apply on the first publish; on later publishes only if given.

Expire: `7d`, an RFC3339 date, or `never`.

Link expiry (`pa share --link --expire ...`): after it passes, the secret URL shows "link expired" (410) and old viewer grants stop working. The owner is unaffected and can extend it. Changing to another share mode clears it; `--rotate` keeps it.

Open pages show a bar "Version N is available. Reload" when a new version is published (no automatic reload).

## Exit codes

| Code | Meaning | From |
|---|---|---|
| 0 | ok | also `created:false` |
| 1 | internal | 500, bugs |
| 2 | usage | bad flags, local validation |
| 3 | auth | 401, 403, no token |
| 4 | not found | 404 |
| 5 | conflict | 409 (slug in trash) |
| 6 | invalid input | 400, 413, 422 |
| 7 | unreachable | network error, 502-504, 429 after 3 tries |
