# Personal Artifacts: build spec

Status: draft, not built until the owner has read it (D16). Source: `docs/report.html`, `docs/decisions.md` (D1-D26, fixed; D10 replaces D6, D17 replaces D12). No open product choices remain.

Working names: binary and CLI `pa`; public URL `https://artifacts.example`.

---

## 1. Scope

Every feature in the report's features table is in scope (D18). Built in ordered milestones; each milestone is usable on its own (task list: section 23).

| Milestone | Features | Spec |
|---|---|---|
| M1 Core server | publish HTML/Markdown/folder, stable page id, versions, rollback, storage setting, tokens, sharing modes, expiry + trash | 3-9 |
| M2 Agent path + deploy | CLI, skill, Docker image, Helm, releases, e2e | 10-13 |
| M3 Gallery | owner login, list, search (title/id/tags), tags, filter by account, versions, share controls, trash, tokens. Card grid with a live preview per page (D37, D38) | 4, 7 |
| M4 Page runtime | live update, view counts, expiring share link | 15-17 |
| M5 Comments | comments pinned to text; agent reads and replies | 18 |
| M6 Compare + print | Confluence-style version compare (added text green, removed red) (D21); export via the browser's own print from a clean print view (D22) | 19 |
| M7 Page services | page data store, secret-hiding proxy | 20-21 |

Out of scope (decided): MCP server (D8), OIDC (D5), per-page sub-addresses or wildcard certificate (D10), A2UI (D17), any headless browser or Chromium container, image compare or image export (D21, D22), per-viewer data (D23), more than one replica, Postgres.

---

## 2. Architecture

- One Go module, one static binary `pa` (CGO off). `pa serve` runs the server; every other subcommand is the CLI.
- One domain (D10). Path families on that one host:

| Path | What |
|---|---|
| `/page/<id>` | framed view: app shell (bar + page in a frame), the canonical link (D31) |
| `/full/<id>` | full-page shell (D31) |
| `/embed/<id>/...` | bare content of the current version |
| `/embed/<id>@<n>/...` | version n of a page |
| `/embed/<id>@<a>~<b>/...` | compare view: version b with changes since a marked (M6); shell link `/page/<id>@<a>~<b>` |
| `/_pa/...` | viewer helpers: secret link, password form, Markdown assets; from M4 also the page runtime endpoints (live, data, proxy, comments) |
| `/api/v1/...` | JSON API |
| everything else | gallery UI, login, `/review/<id>` (redirects to `/page/<id>?comments=1`), `/healthz`, `/readyz`, `/static/` |

- Page `<id>` = the page slug column. The server always gives a new page its random ID (D28); callers cannot choose one.
- SQLite (`modernc.org/sqlite`, WAL mode) for metadata on the PVC.
- Blob storage behind one interface (`gocloud.dev/blob`): file or S3.
- Background sweeper goroutine (expiry, trash purge, blob GC, DB backup).
- Single replica, `Recreate` rollout.

Package layout:

| Path | Role |
|---|---|
| `cmd/pa/main.go` | subcommand dispatch |
| `internal/config` | env parsing and validation |
| `internal/db` | SQLite open, embedded migrations, queries |
| `internal/blob` | storage interface + file/s3/mem |
| `internal/ingest` | archive unpack, validation, manifest, hashing |
| `internal/markdown` | Markdown to HTML, template, embedded assets |
| `internal/auth` | tokens, owner login, sessions, viewer grants, rate limit |
| `internal/api` | `/api/v1` handlers |
| `internal/content` | `/page/`, `/full/`, `/embed/` and `/_pa/` serving, page CSP, shells |
| `internal/gallery` | server-rendered gallery (html/template + small vanilla JS, embedded) |
| `internal/sweeper` | clean-up and backup jobs |
| `internal/cli` | CLI commands, client, output, exit codes |
| `internal/runtime` | page runtime: HTML injection, page tokens, live-update broker (M4) |
| `internal/stats` | view counts (M4) |
| `internal/comments` | comments and anchors (M5) |
| `internal/diff` | HTML text diff for compare view (M6) |
| `internal/datastore` | page data store (M7) |
| `internal/proxy` | secret-hiding proxy, secret encryption (M7) |
| `skills/personal-artifacts/` | agent skill (section 13) |
| `deploy/helm/personal-artifacts/` | Helm chart |

Dependencies kept small: stdlib `net/http` (1.22 patterns), `flag`; `modernc.org/sqlite`, `gocloud.dev/blob` (fileblob, s3blob, memblob), `github.com/yuin/goldmark` (+ meta, highlighting via chroma), `golang.org/x/crypto` (argon2id); from M6 `golang.org/x/net/html` and `github.com/sergi/go-diff`. No web framework, no headless browser.

---

## 3. Data model (SQLite, migration 0001)

All times are UTC unix seconds. IDs are integer PKs unless stated.

| Table | Columns | Notes |
|---|---|---|
| `tokens` | id, label UNIQUE, prefix, hash (sha256 hex), created_at, last_used_at, revoked_at | label = machine/account name; shown in gallery as "account" |
| `sessions` | id_hash PK, created_at, expires_at, last_seen_at, user_agent | owner gallery sessions |
| `pages` | id, slug UNIQUE, title, current_version, share_mode (`private`/`link`/`password`/`public`), password_hash, share_epoch, expires_at NULL, idle_exempt BOOL, trashed_at NULL, trash_reason (`manual`/`expired`/`idle`), last_viewed_at, created_at, updated_at, created_by_token, updated_by_token | default share_mode `private` (D1) |
| `versions` | id, page_id, number, manifest_hash, kind (`html`/`markdown`/`site`), entry (path served at `/embed/<id>/`), title, size_bytes, file_count, token_id, created_at; UNIQUE(page_id, number) | number starts at 1, strictly increasing |
| `version_files` | version_id, path, blob_sha256, size, content_type, role (`source`/`rendered`); PK(version_id, path) | |
| `blobs` | sha256 PK, size, created_at | for GC |
| `page_tags` | page_id, tag; PK(page_id, tag) | tag `^[a-z0-9][a-z0-9-]{0,31}$` |
| `schema_migrations` | version, applied_at | |

Later migrations (one per milestone, never edit 0001):

| Migration | Table / change | Columns |
|---|---|---|
| 0002 (M4) | `pages` add | `share_expires_at NULL`, `views_total` (default 0) |
| 0002 (M4) | `page_views_daily` | page_id, day (`YYYY-MM-DD`), views, uniques; PK(page_id, day) |
| 0003 (M5) | `pages` add | `viewer_comments BOOL` (default 0) (D19) |
| 0003 (M5) | `comments` | id, page_id, version_number, parent_id NULL, author_kind (`owner`/`agent`/`viewer`), author_label, body (plain text, max 10 KB), anchor JSON NULL, state (`open`/`resolved`), created_at, updated_at |
| 0004 (M7) | `page_data` | page_id, key, value (JSON text), updated_at; PK(page_id, key) |
| 0004 (M7) | `secrets` | id, name UNIQUE, ciphertext, nonce, upstream_base, inject_kind (`header`/`query`), inject_name, inject_template, rate_per_min, created_at, updated_at |
| 0004 (M7) | `secret_pages` | secret_id, page_id; PK(secret_id, page_id) |

M6 needs no migration. Purging a page also deletes its comments, views, data and `secret_pages` rows.

Rules:
- `manifest_hash` = sha256 of sorted `path\0sha256\n` lines of all files.
- Secret-link token is not stored: `secret = base32(HMAC(PA_SECRET_KEY, "link|" + page_id + "|" + share_epoch))[:26]`. Rotate = bump `share_epoch`.
- Bumping `share_epoch` (any share change) invalidates all viewer grants for the page.
- Slug column (= page ID in URLs, D28): always server-given, 8 random chars `[a-z0-9]` (retry on collision). Callers cannot choose it; no migration or rename.

Blob layout in storage: `blobs/sha256/<aa>/<full-hash>`; backups: `backups/meta-<yyyymmddThhmmss>.sqlite`.

---

## 4. HTTP API (`/api/v1`)

Auth: `Authorization: Bearer pa_...` (CLI) or owner session cookie (gallery JS). Cookie-authenticated non-GET requests must carry an `Origin` equal to `PA_PUBLIC_URL`; `Origin: null` (sandboxed pages) is always rejected. GET endpoints have no side effects.
Errors: `{"error":{"code":"<code>","message":"..."}}`.

| Method + path | Body / query | Result |
|---|---|---|
| `GET /healthz` | | 200 `ok` (process up) |
| `GET /readyz` | | 200 when DB and storage reachable |
| `GET /api/v1/whoami` | | `{token_label}` or `{owner:true}` |
| `GET /api/v1/audit` (D52) | `slug, limit (<=500, default 50), before (entry id)` | `{entries:[{id, at, actor, action, slug, details, summary}], next_before}`, newest first; `actor` = `web`, `token:<label>` or `system` |
| `POST /api/v1/publish` | multipart: `meta` (JSON) + `archive` (tar.gz) | `201` new version, `200` unchanged; body = Publish result |
| `GET /api/v1/pages` | `q, tag, account, state=active\|trash, limit (<=200), cursor` | `{pages:[Page], next_cursor}` |
| `GET /api/v1/pages/{slug}` | | `Page` with `versions_count`, `tags` |
| `PATCH /api/v1/pages/{slug}` | `{title?, tags?, expires_at?\|null, idle_exempt?}` | `Page` |
| `GET /api/v1/pages/{slug}/versions` | | `{versions:[Version]}` |
| `GET /api/v1/pages/{slug}/versions/{n}/archive` | `n` or `current` | tar.gz of `source` files |
| `POST /api/v1/pages/{slug}/rollback` | `{to:n}` | new `Version` (copy of n's manifest) |
| `PUT /api/v1/pages/{slug}/share` | `{mode, password?, rotate?}` | `{mode, url, secret_url?}` |
| `DELETE /api/v1/pages/{slug}` | `?purge=true` (only if already trashed) | 200 `Page` (trashed) / 204 purged |
| `POST /api/v1/pages/{slug}/restore` | | `Page` |
| `GET/POST /api/v1/tokens`, `DELETE /api/v1/tokens/{id}` | `{label}` | session only (Bearer rejected, 403). Create returns plaintext once |

Added by later milestones (same auth rules):

| M | Method + path | Body / query | Result |
|---|---|---|---|
| M4 | `PUT /api/v1/pages/{slug}/share` gains `expire?: "7d"\|"<RFC3339>"\|null` | link mode only | `share_expires_at` in result |
| M4 | `GET /api/v1/pages/{slug}/stats` | `days (<=365)` | `{total, views_7d, views_30d, days:[{day, views, uniques}]}` |
| M5 | `GET /api/v1/pages/{slug}/comments` | `state=open\|resolved\|all, since, version` | `{comments:[Comment]}` (threads flattened, `parent_id` set) |
| M5 | `POST /api/v1/pages/{slug}/comments` | `{body, parent_id?, anchor?, version?}` | `Comment`; author = owner (session) or agent (token label) |
| M5 | `PATCH /api/v1/comments/{id}` | `{state?, body?}` | `Comment` |
| M5 | `DELETE /api/v1/comments/{id}` | | 204 |
| M5 | `PUT /api/v1/pages/{slug}/share` gains `viewer_comments?: bool` | | `viewer_comments` in result (D19) |
| M6 | `GET /api/v1/pages/{slug}/compare` | `a, b` | `{url, added_words, removed_words, files:[{path, status: added\|removed\|changed\|same, added_words, removed_words}]}` |
| M7 | `GET/PUT/DELETE /api/v1/pages/{slug}/data[/{key}]` | JSON value | owner view and edit of the page data store |
| M7 | `GET/POST /api/v1/secrets`, `PUT/DELETE /api/v1/secrets/{name}` | `{name, value?, upstream_base, inject_kind, inject_name, inject_template, rate_per_min}` | secret metadata; value never returned |
| M7 | `PUT/DELETE /api/v1/secrets/{name}/pages/{slug}` | | attach/detach secret to a page |
| D45 | `GET/DELETE /api/v1/pages/{slug}/files`, `GET/PUT/DELETE /api/v1/pages/{slug}/files/{name}` | raw bytes | owner view of the files stored by the page (section 26) |
| D45 | `GET /api/v1/pages/{slug}/versions/{n\|current}/files` | | `{version, entry, size_bytes, files:[{path, size, content_type, role}]}`: the page's own files |
| D46, D47 | `PATCH /api/v1/pages/{slug}` | `{allow?:[...], files_max_file_mb?: N\|null, files_max_page_mb?: N\|null}` | server feature switches (`data`, `files`) and storage limits (`null` = server default); also accepted in publish `meta` |

Publish `meta`: `{id?, title?, tags?[], expire?: "7d"|"<RFC3339>"|"never", share?: mode, password?}` (D28).
- No `id`: create a new page with a new server-given random ID. `id`: update that page; unknown id `404 not_found` (never creates).
- A `slug` field in meta is rejected: `422 invalid_meta` (use `id`).
- `share`/`password` apply on first publish; on later publishes only if present.
- `expire`/`tags`/`title` apply when present.
- Same `manifest_hash` as the current version: no new version, `200`, `created:false` (retry safe). If title, tags, expire or share differ, the page fields are updated (still no new version).
- Page in trash: `409 slug_trashed`.
- Archive limits: `PA_MAX_UPLOAD_MB` (413 `too_large`), `PA_MAX_FILES` (422), path rules (422 `invalid_archive`).

Publish result / `Page` core fields: `slug, url, version, created, kind, title, share_mode, secret_url?, expires_at, trashed_at, tags, account, updated_at, size_bytes, versions_bytes, allow, files` (`size_bytes` = current version; `versions_bytes` = all versions, identical files counted once, D56; `files` = `{count, bytes, max_file_mb, max_page_mb, custom_file_limit, custom_page_limit}`, D46). `url` = `PA_PUBLIC_URL/page/<slug>` (no trailing slash; compare url `.../page/<slug>@a~b`).

Error code to HTTP: `unauthorized` 401, `forbidden` 403, `not_found` 404, `slug_trashed`/`conflict` 409, `too_large` 413, `invalid_*` 422, `rate_limited` 429, `internal` 500.

Gallery (HTML) routes: `GET /login`, `POST /login`, `POST /logout`, `GET /` (list), `GET /details/{slug}`, `GET /trash`, `GET /tokens`, `/static/*`. Later: `/review/{slug}` (302 to `/page/<slug>?comments=1`, `&v=n` kept), `/compare/{slug}?a=&b=` (302 to `/page/<slug>@a~b`), `/secrets` (M7).

Gallery look (D38, D37): dark UI from the viewer bar palette, direction C "Sidebar gallery": left sidebar (logo slot `static/icon.svg`, nav Pages/Trash/Tokens/Secrets, log out, and under it the running version linked to its GitHub release (D49; `dev` builds show no link)), main area right. The pages overview is a card grid: preview, linked title, views (total, 30d), updated, version, tags, share badge, small slug/account/last viewed, buttons Open page and Settings. The preview is a lazy, non-interactive `/embed/<id>/?_pa=preview` frame scaled down; `_pa=preview` is not a visit, so it counts no view and sets no `last_viewed_at` (D25). Forms, ids and `data-` hooks of `static/app.js` are unchanged.

Static files (D40): every URL of an app-owned static file carries a hash of the file's content, under `/static/` (`style-<hash>.css`, `app-<hash>.js`, `icon-<hash>.svg`) and under `/_pa/assets/` (runtime, print, diff, shell, markdown and chroma CSS). They are served `Cache-Control: public, max-age=31536000, immutable`; an unknown name is a 404 with `no-store`. Templates link them with `{{static "style.css"}}`. Stored markdown pages link the plain `markdown.css` and `chroma.css`; the server swaps in the hashed names when it serves the page, and the plain names answer `public, no-cache` with an ETag. The vendored mermaid file keeps its pinned release in the name.

Error codes added later: `share_expired` 410, `quota_exceeded` 413, `owner_only` 403, `upstream_blocked` 403, `upstream_error` 502.

---

## 5. Ingest and Markdown

Ingest (`internal/ingest`):
- Accept tar.gz only. Reject: absolute paths, `..`, symlinks/hardlinks/devices, paths > 255 bytes, non-UTF-8 names, duplicate paths.
- Kind: single `.md` file = `markdown`; single `.html`/`.htm` = `html`; else `site`.
- Entry: `index.html` if present, else the single html file, else rendered `index.md`, else 422 `invalid_archive` (no entry).
- Content-Type by extension table (embed; fallback `application/octet-stream`). Never sniff.
- Title: `<title>` of entry, else first `# ` heading, else Markdown front matter `title`, else slug.
- Warn (response field `warnings[]`, not an error) when HTML in the archive uses root-absolute URLs (`src="/..."`, `href="/..."`): pages live under `/embed/<id>/`, so only relative paths work. Text names `/embed/<id>/`.
- Blobs written before the DB transaction; DB tx creates version + files; orphan blobs cleaned by GC.

Markdown (`internal/markdown`):
- Every `x.md` in the archive is rendered to `x.html` (role `rendered`) unless `x.html` already exists; source kept (role `source`).
- goldmark: GFM (tables, task lists, strikethrough, autolinks), footnotes, auto heading IDs, YAML front matter (`title`, `tags` read), raw HTML allowed (page content runs under the locked-frame header).
- Code highlighting: chroma, CSS classes, light + dark theme via `prefers-color-scheme`.
- ```` ```mermaid ```` blocks become `<pre class="mermaid">`; page loads `/_pa/assets/mermaid-<ver>.min.js` (vendored, pinned, embedded in binary; same origin, so allowed by the page CSP). No CDN.
- One embedded HTML template: readable column, light/dark CSS, `<title>` from front matter or first heading. Asset links in the template are root-absolute to `/_pa/assets/`.
- Golden-file tests for each feature.

---

## 6. Storage interface and config

```go
type Store interface {
    Put(ctx context.Context, key string, r io.Reader, size int64, contentType string) error
    Open(ctx context.Context, key string) (io.ReadSeekCloser, Attrs, error) // Attrs: Size, ModTime
    Exists(ctx context.Context, key string) (bool, error)
    Delete(ctx context.Context, key string) error
    List(ctx context.Context, prefix string, fn func(key string) error) error
    Ping(ctx context.Context) error
}
```

- Implemented once over `gocloud.dev/blob`; `PA_STORAGE_URL` picks the driver.
  - `file:///data/artifacts` (default, D7)
  - `s3://bucket?endpoint=https://garage.example&region=garage&use_path_style=true` with `AWS_ACCESS_KEY_ID` / `AWS_SECRET_ACCESS_KEY`
  - `mem://` for tests
- `Open` must support seeking (`http.ServeContent` for Range). If the S3 reader cannot seek, wrap with range reads.
- SQLite always on the PVC (`PA_DB_PATH`), also when blobs are on S3.

---

## 7. Auth and sharing

Owner (gallery):
- Single owner, password only. `PA_OWNER_PASSWORD_HASH` (argon2id PHC string) from a k8s Secret. `pa admin hash-password` prints a hash (reads stdin).
- Session cookie `__Host-pa_session`: random 32 bytes, stored hashed, HttpOnly, Secure, SameSite=Lax, Path=/, TTL `PA_SESSION_TTL` (default 30d, sliding).
- Login rate limit: 5 failures per IP per 15 min, then 429; constant-time compare.

Machine tokens (CLI):
- Format `pa_<43 chars base62>`; store sha256 + 8-char prefix. Shown once.
- Create/revoke in gallery, or bootstrap with `pa admin token create --label <name>` (runs against `PA_DB_PATH` directly, for `kubectl exec`).
- Every token has full owner rights except token management. `last_used_at` updated at most once per minute.

Viewers (`/page/`, `/full/`, `/embed/` all use the same rules, D31), D1:

| Mode | Who gets in | How, when no valid grant |
|---|---|---|
| `private` (default) | owner | owner session cookie is enough; else 302 to `/login?next=/page/<id>` |
| `link` | owner, holders of the secret URL | `/_pa/s/<id>/<secret>` sets grant, 302 to `/page/<id>` (with `?_pa=print`: `/embed/<id>/?_pa=print`); else as private |
| `password` | owner, anyone with the password | `/_pa/login/<id>` form; POST checks argon2id hash, sets grant, 302 to `/page/<id>` |
| `public` | anyone | no check |

- Grant cookie `__Host-pa_g_<id>`: `{page_id, kind, share_epoch, exp}` + HMAC, HttpOnly, Secure, SameSite=Lax, Path=/. TTL `PA_VIEWER_TTL` (30d).
- Grant valid only if `share_epoch` matches and kind is allowed by the current mode.
- Private/unknown/trashed pages answer the same redirect to non-owners (no existence oracle); owner sees 404/410.
- Password form rate limit: 10 failures per IP per page per 15 min.
- Version paths (`/embed/<id>@<n>/`, shell `/page/<id>?v=n`) use the page's share settings and the same grant.
- Tokenized content path (section 8): for non-public pages the sandboxed document gets `/embed/~<path-token>/<id>.../`, because an opaque origin sends no cookie on subresource requests. The path token only reads that page's content files; it is not a page token and gives no owner powers.

Why the shared domain stays safe with the locked frame on: page code runs in an opaque origin, so its requests to `/api` are cross-site (`Origin: null`). `SameSite=Lax` cookies are not sent on them, CORS blocks reading responses, and the Origin check rejects writes.

---

## 8. Content isolation and headers

Routing under `/embed/` (the shells `/page/` and `/full/` are in section 24):
- `/embed/<id>` redirects to `/embed/<id>/`. `/embed/<id>@<n>/` = version n.
- Path resolution: `/` to entry; `dir/` to `dir/index.html`; `x` missing but `x.html` present serves it; else archive `404.html` with 404, else plain 404.
- Trashed page: 410 page. Expired-but-not-swept page: treated as trashed.
- No reserved paths inside a page; helpers live under `/_pa/`.

Tokenized path (non-public pages): the locked frame has an opaque origin, so the browser sends no SameSite=Lax cookie (owner session or viewer grant) on the page's own CSS, JS, image and fetch requests. Therefore:
- `/embed/~<token>/<id>[@n|@a~b]/<path>`; `<token>` is a path token (not a page token, see section 15). `~` cannot start a page ID, so the form is unambiguous. Relative URLs in the page keep the token.
- Path token: HMAC-signed `{page_id, created_at, share_epoch, via (owner/link/password), exp}` with its own MAC domain, so a path token never verifies as a page token and the reverse. `via` is how access was proven, used only to re-check the page's current share settings: owner always; link needs link mode and an unexpired share link; password needs password mode.
- Authorised by the path token alone, cookies ignored: signature, expiry, page matches `<id>`, share_epoch, not trashed or expired, and the `via` check. It covers every version and compare path of that one page and reads content files only; every `/_pa/` runtime endpoint rejects it.
- Invalid token: a frame navigation (`Sec-Fetch-Dest` iframe/frame) gets a small 401 page ("This view has expired. Reload the page."), because a login page cannot render in a frame; other document navigations (`document`, or `Accept: text/html`) get 302 to the clean URL (cookie check, new token); anything else gets 403. A frame that reaches a clean URL without access also gets the 401 page, the same for unknown, private and trashed pages.
- The page token injected into tokenized HTML has `viewer_kind=owner` only when that request carries a valid owner session cookie (a same-site shell navigation does); else `link` or `password` per `via`; else `public` (never owner). The secret proxy therefore works for the owner inside the shell and not from a copied URL.
- Clean path `/embed/<id>.../<path>` of a non-public page: cookie check as before; HTML answers 302 to the tokenized path (fresh token, query kept, e.g. `?_pa=print`); other files are served directly. Public pages never redirect and never carry a token.
- The shells set the frame `src` to the tokenized path. "Copy embed link", API `url` fields and CLI output stay clean URLs.
- Tokenized responses: HTML `Cache-Control: private, no-cache` and `Vary: Cookie` (the injected token kind depends on the owner cookie), other files `private`, never `public`; no cookie set. The server's request log replaces the token with `REDACTED`.

Own files and CORS (D42): the locked frame's opaque origin makes a page's `fetch`/XHR, module script and font requests for its own files cross-origin. Every `/embed/` response therefore carries `Access-Control-Allow-Origin: *` (never `Access-Control-Allow-Credentials`), and `OPTIONS` answers 204 with methods `GET, HEAD`, headers `*`, max-age 600, the same for every path. `*` never allows a request with cookies, so a clean (cookie-checked) path stays unreadable from other sites; a tokenized path is authorised by its token.

Locked frame (D10): `PA_PAGE_SANDBOX=true` (default) adds to every `/embed/` response:
`Content-Security-Policy: sandbox allow-scripts allow-forms allow-popups allow-popups-to-escape-sandbox allow-modals allow-downloads` (never `allow-same-origin`, never `allow-top-navigation`).
- Effect: opaque origin; page JS cannot read cookies, call the API with the owner session, or read other pages.
- Known limit: `localStorage`/`sessionStorage`/IndexedDB throw in the page (same as Claude Artifacts). Skill tells agents to wrap them in try/catch.
- `PA_PAGE_SANDBOX=false`: header dropped. Pages then run with full owner rights on the gallery origin. Documented as "only for pages you trust"; startup logs a warning.

Source allow-list (D11, D15), second CSP header on `/embed/` responses. Scripts, styles and fonts are limited to the CDN list; images, media and data calls (fetch/XHR/WebSocket) may go to any outside site:

| Directive | Default (`PA_PAGE_SOURCES=claude`) |
|---|---|
| `default-src` | `'self' data: blob:` |
| `script-src` | `'self' 'unsafe-inline' 'unsafe-eval' https://cdnjs.cloudflare.com https://cdn.jsdelivr.net https://unpkg.com https://cdn.tailwindcss.com https://code.jquery.com` |
| `style-src` | `'self' 'unsafe-inline' https://fonts.googleapis.com` |
| `font-src` | `'self' data: https://fonts.gstatic.com` |
| `img-src`, `media-src` | `'self' data: blob: https:` (D15) |
| `connect-src` | `'self' data: blob: https: wss:` (D15) |
| `frame-ancestors` | `'self'` |
| `base-uri` | `'self'` |
| `form-action` | `'self'` |

- `PA_PAGE_SOURCES_EXTRA="https://a.example https://b.example"`: appended to script, style and font sources (images, media and data calls are already open).
- `PA_PAGE_SOURCES=open`: this header is not sent (locked frame stays if `PA_PAGE_SANDBOX=true`).
- Policy is built once at startup; unit tests assert the exact strings.

Other `/embed/` headers:

| Header | Value |
|---|---|
| `X-Content-Type-Options` | `nosniff` |
| `Referrer-Policy` | `no-referrer` |
| `Permissions-Policy` | `camera=(), microphone=(), geolocation=(), usb=(), payment=()` (stays so: the microphone goes through the app bridge, section 25) |
| `X-Robots-Tag` | `noindex, nofollow` |
| `Cache-Control` | non-public: `private, no-cache`; public current: `public, no-cache`; version paths: `max-age=31536000, immutable` (+`private` unless public). From M4, HTML responses carry a fresh page token, so HTML is always `no-cache`; other files keep these rules |
| `Vary` | `Cookie` (non-public) |
| `ETag` | blob sha256 |

- The server sets no cookie on `/embed/` or shell responses. No `_headers`/`_redirects` files honoured.
- `/_pa/` HTML (login, 410): `default-src 'none'; style-src 'self'; form-action 'self'; frame-ancestors 'none'`. `/_pa/assets/` is static, long-cached.

Gallery and API headers: `Strict-Transport-Security: max-age=31536000`, `X-Frame-Options: DENY`, `Content-Security-Policy: default-src 'self'; img-src 'self' data:; object-src 'none'; base-uri 'none'; frame-ancestors 'none'`, nosniff, `Referrer-Policy: same-origin`.

---

## 9. Expiry, trash, sweeper

Runs at start and every `PA_SWEEP_INTERVAL` (1h). Each step in its own transaction; clock injectable for tests.

| Step | Rule |
|---|---|
| Expire | `expires_at <= now` and not trashed: `trashed_at=now, trash_reason=expired` |
| Idle | only if `PA_IDLE_DAYS > 0`: `expires_at IS NULL`, not `idle_exempt`, `COALESCE(last_viewed_at, created_at) < now - idle`: trash with `idle`. Off by default (pages permanent by default) |
| Purge | `trashed_at < now - PA_TRASH_DAYS` (7): delete page, versions, files, tags |
| Blob GC | delete `blobs` rows and objects not referenced by `version_files` and older than 1h (protects in-flight uploads) |
| Sessions | delete expired sessions |
| Backup | every `PA_BACKUP_INTERVAL` (6h): `VACUUM INTO` temp file, `Put` to `backups/`, keep newest `PA_BACKUP_KEEP` (14) |

- `last_viewed_at` written at most once per hour per page (in-memory throttle), on a 200 that serves a page's HTML document from `/embed/` (not sub-files, not `_pa=preview`).
- Restore clears `trashed_at`/`trash_reason`; if reason was `expired`, also clears `expires_at`; if reason was `idle`, also sets `last_viewed_at = now` (D29), so the idle clock restarts.
- `pa publish --expire never` sets `expires_at=NULL` and `idle_exempt=1`.

---

## 10. CLI contract

Install (D13): GitHub releases (goreleaser: linux/darwin, amd64/arm64, checksums) and `go install <module>/cmd/pa@<tag>`.

Global flags: `--server URL` (env `PA_SERVER`), `--token` (env `PA_TOKEN`), `--json`, `-q/--quiet`. Config file `$XDG_CONFIG_HOME/pa/config.json` `{server, token}`, mode 0600. Precedence: flag > env > file.

| Command | Does | `--json` output |
|---|---|---|
| `pa login --server URL` | reads token from stdin, checks `whoami`, saves config | `{server, token_label}` |
| `pa whoami` | | `{server, token_label}` |
| `pa publish <file\|dir> [--id id] [--title t] [--tag x]... [--expire 7d\|date\|never] [--share mode] [--password-stdin]` | no `--id` creates a page (server gives the ID, returned as `slug`); `--id` updates it; `--slug` is a usage error (exit 2, hint to use `--id`); tar.gz pack (skips `.git/`, `.DS_Store`), upload | Publish result (+ `warnings`) |
| `pa list [--q] [--tag] [--account] [--trash] [--limit]` | | `{pages:[...]}` |
| `pa info <slug>` | | `Page` |
| `pa versions <slug>` | | `{versions:[...]}` |
| `pa rollback <slug> --to N` | | `Version` |
| `pa pull <slug> [--version N] [--out dir]` | downloads source, refuses to overwrite non-empty dir without `--force` | `{slug, version, out, files}` |
| `pa share <slug> --private\|--link [--rotate]\|--password-stdin\|--public` | | `{mode, url, secret_url?}` |
| `pa expire <slug> <7d\|date\|never>` | | `Page` |
| `pa tag <slug> [--add x] [--rm y]` | | `Page` |
| `pa open <slug> [-v N]` | opens `/page/<slug>` (`?v=N` with `-v`) in browser (prints it if no browser) | `{url}` |
| `pa rm <slug>` | to trash | `Page` |
| `pa restore <slug>` | | `Page` |
| `pa purge <slug>` | only when trashed | `{slug, purged:true}` |
| `pa serve` | server | |
| `pa admin token create --label L` / `pa admin hash-password` | ops, local DB | `{label, token}` / hash |
| `pa version` | | `{version, commit}` |

Added by later milestones:

| M | Command | `--json` output |
|---|---|---|
| M4 | `pa share <slug> --link --expire 7d\|date\|never` | `{mode, url, secret_url, share_expires_at}` |
| M4 | `pa stats <slug> [--days 30]` | stats object (section 17) |
| M5 | `pa comments <slug> [--state open\|resolved\|all] [--since RFC3339]` | `{comments:[{id, parent_id, version, author_kind, author_label, body, path, quote, state, created_at}]}` |
| M5 | `pa comments reply <id> --body-stdin` / `pa comments add <slug> --body-stdin` | `Comment` |
| M5 | `pa comments resolve <id>` / `reopen <id>` / `rm <id>` | `Comment` / `{id, deleted:true}` |
| M5 | `pa share <slug> --comments on\|off` | `{..., viewer_comments}` |
| M6 | `pa compare <slug> <a> <b> [--open]` | compare summary (section 4) incl. `url` |
| M6 | `pa export <slug> [--version N]` | `{url}` = `/embed/<slug>[@n]/?_pa=print` (secret link: `/_pa/s/...?_pa=print`): opens the print view in the browser (prints URL if no browser); no file is written by the CLI |
| M7 | `pa data <slug> list\|get <key>\|set <key> --value-stdin\|rm <key>\|clear` | `{items:[{key, value, updated_at}]}` / item |
| M7 | `pa secret list\|set <name> --upstream URL --header "Name: tmpl"\|--query name --value-stdin\|rm <name>` | secret metadata, never the value |
| M7 | `pa secret attach\|detach <name> <slug>` | `{name, pages:[...]}` |
| D47 | `pa allow <slug> [data] [files] \| none` | `Page` (see `allow`); sets the whole list of server feature switches; no feature argument shows the current list |
| D46, D47 | `pa publish ... [--allow data,files] [--file-mb N] [--page-mb N]` | Publish result |
| D45 | `pa files <slug> list` | `{files:[{name, size, content_type, created_at, updated_at}], count, bytes, max_file_mb, max_page_mb}` |
| D45 | `pa files <slug> get <name>... \| --all [--out dir] [--force]` | `{slug, files:[{name, path, size, content_type}]}` |
| D45 | `pa files <slug> put <file> [--name n]` / `rm <name>` / `clear` | file item / `{name, deleted:true}` / `{slug, cleared:true}` |
| D46 | `pa files <slug> limit [--file-mb N\|default] [--page-mb N\|default]` | `{count, bytes, max_file_mb, max_page_mb, custom_file_limit, custom_page_limit}` |
| D52 | `pa audit [<slug>] [--limit 50]` | `{entries:[{id, at, actor, action, slug, details, summary}], next_before}`; plain: one line per entry (time, actor, action, slug, summary) |

Output rules:
- Without `--json`: human text; `publish` prints only the URL on stdout (warnings on stderr).
- With `--json`: exactly one JSON object on stdout, success or error. Errors: `{"error":{"code","message"}}`. Logs/progress only on stderr.
- Secrets never in argv: passwords and tokens via stdin.

Exit codes:

| Code | Meaning | From |
|---|---|---|
| 0 | ok (also `created:false`) | |
| 1 | internal / unexpected | 500, bugs |
| 2 | usage error | bad flags, local validation |
| 3 | auth | 401, 403, no token configured |
| 4 | not found | 404 |
| 5 | conflict | 409 (e.g. slug in trash) |
| 6 | invalid input | 413, 422 |
| 7 | server unreachable | network error, 502-504, 429 after retries |

- Retries: 3 tries with backoff on network errors, 429, 502-504. Publish retry on a lost reply or 502-504 is safe only with `--id` (idempotent by manifest hash); a create (no `--id`) retries only on 429.

---

## 11. Configuration (server env)

| Var | Default | Notes |
|---|---|---|
| `PA_LISTEN` | `:8080` | |
| `PA_PUBLIC_URL` | required | e.g. `https://artifacts.example`; used for links and the Origin check. `http://` only with `PA_DEV=1` |
| `PA_DB_PATH` | `/data/meta.sqlite` | |
| `PA_STORAGE_URL` | `file:///data/artifacts` | |
| `PA_SECRET_KEY` | required | >= 32 bytes base64; HMAC for grants and link secrets |
| `PA_OWNER_PASSWORD_HASH` | required | argon2id PHC |
| `PA_PAGE_SANDBOX` | `true` | locked-frame header on page content (D10) |
| `PA_PAGE_SOURCES` | `claude` | `claude` = script/style/font allow-list in section 8, images/media/data calls open (D11, D15); `open` = no source limits |
| `PA_PAGE_SOURCES_EXTRA` | empty | space-separated origins added to the script/style/font allow-list |
| `PA_SESSION_TTL` | `720h` | |
| `PA_VIEWER_TTL` | `720h` | |
| `PA_TRASH_DAYS` | `7` | |
| `PA_IDLE_DAYS` | `0` (off) | |
| `PA_SWEEP_INTERVAL` | `1h` | |
| `PA_BACKUP_INTERVAL` / `PA_BACKUP_KEEP` | `6h` / `14` | interval `0` disables |
| `PA_MAX_UPLOAD_MB` / `PA_MAX_FILES` | `50` / `2000` | |
| `PA_TRUSTED_PROXIES` | `10.0.0.0/8` | for client IP (rate limit) from `X-Forwarded-For` |
| `PA_LOG_LEVEL` | `info` | slog JSON |
| `PA_DEV` | `0` | allows `http://` public URL; cookies drop `Secure` and `__Host-` prefix |
| `AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY` | | S3 only |
| `PA_RUNTIME` | `true` | M4: inject page runtime into HTML (needed for live update, comments, data store, proxy) |
| `PA_LIVE_UPDATE` | `true` | M4; reload bar (D20) |
| `PA_PAGE_TOKEN_TTL` | `24h` | M4 |
| `PA_STATS` | `true` | M4 view counts |
| `PA_DIFF_MAX_KB` | `5120` | M6: larger HTML files show a "too large to compare" note instead of marks |
| `PA_DATA_MAX_KB_PER_PAGE` / `PA_DATA_MAX_VALUE_KB` | `1024` / `64` | M7 |
| `PA_PROXY_TIMEOUT` / `PA_PROXY_MAX_MB` | `30s` / `10` | M7 |
| `PA_PROXY_ALLOW_PRIVATE` | `false` | M7: allow upstreams on private/loopback IPs |
| `PA_FILES_MAX_FILE_MB` / `PA_FILES_MAX_MB_PER_PAGE` | `5` / `100` | D46: default limits of page file storage; a page can have its own |

Startup fails fast with a clear message on any invalid or missing required value.

---

## 12. Docker image, Helm, releases

Dockerfile (multi-stage):
- Build: `golang:<pinned>-alpine`, `CGO_ENABLED=0`, `-trimpath -ldflags "-s -w -X main.version=..."`.
- Run: `gcr.io/distroless/static-debian12:nonroot`, UID 65532, `ENTRYPOINT ["/pa"]`, `CMD ["serve"]`, `EXPOSE 8080`.
- Target size < 30 MB (check fails above 60 MB, D30). Platforms: linux/amd64, linux/arm64.

Helm chart `deploy/helm/personal-artifacts`:

| Object | Notes |
|---|---|
| Deployment | `replicas: 1`, `strategy: Recreate`, probes `/healthz` (live), `/readyz` (ready), `runAsNonRoot`, `readOnlyRootFilesystem`, drop all caps, `fsGroup: 65532`, `/tmp` emptyDir |
| PVC | `data` (RWO), size `5Gi` default, `storageClassName` value; mounted `/data` |
| Service | ClusterIP 80 to 8080 |
| Ingress | one host `host`, TLS secret `tls.secretName` |
| Certificate (optional) | `tls.createCertificate: true` creates a cert-manager `Certificate` for `host` with `tls.issuerRef`; else use the existing secret or an ingress annotation. No wildcard (D10) |
| Secret | from `existingSecret` (keys `PA_SECRET_KEY`, `PA_OWNER_PASSWORD_HASH`, optional S3 keys) or chart-created if values given |
| ConfigMap/env | all non-secret `PA_*` from `config:` map; `PA_PUBLIC_URL` derived from `host` |

Values: `image.repository/tag`, `host`, `ingress.className` (`traefik` on k3s), `ingress.annotations`, `tls.*`, `persistence.*`, `storage.url`, `config`, `existingSecret`, `resources` (req 50m/64Mi, limit 512Mi), `nodeSelector`, `tolerations`.
- Upload size: note in values that Traefik has no body limit by default; nginx needs `proxy-body-size`.
- No cluster changes are made by build tasks; chart is only linted and templated.

Releases (D13): `.goreleaser.yaml` (CLI archives + checksums, GitHub Release; no image push) and one manually started GitHub Actions workflow, `release.yml` (`workflow_dispatch`: `version_bump`, `release_type`, `dry_run`). The version comes from git tags only (`scripts/release/next-version.mjs`; prereleases are `X.Y.Z-rc.N`). Flow: `plan` (version, blockers, summary), `checks` (reusable `ci.yml`, incl. an unpushed linux/amd64 image build), goreleaser snapshot, `version` (push the tag), then `binaries` (goreleaser) and `images` (multi-arch to `ghcr.io/ianwijma/personal-artifacts`, `latest` for stable only), then for a stable release `deploy` (pins the image tag in ianwijma/homelab, which Argo CD rolls out). A dry run stops before the tag. See README "Releases".

---

## 13. Skill layout (Skillshare global skill)

```
skills/personal-artifacts/
  SKILL.md              # frontmatter: name, description (trigger text); when + how to call pa
  references/cli.md     # full command table, JSON shapes, exit codes (copied from section 10)
  references/pages.md   # page rules: relative paths, allowed CDNs, storage try/catch, share modes, expiry
  references/feedback.md   # M5: read comments, reply, resolve, republish loop
  references/runtime.md    # M7: window.pa.data and window.pa.fetch; D43-D48: pa.files, pa.microphone and the storage switches
```

Each milestone that adds CLI commands also updates the skill and `references/cli.md` in the same task.

SKILL.md content rules:
- Trigger (D14): only when the user explicitly asks to publish to their own server ("my artifacts", "homelab", "pa"). It does not replace the built-in Artifact tool; the description must say so.
- Always `--json`; parse `url`; report the URL to the user.
- The page ID is server-given (the agent cannot choose it): keep the returned `slug` and pass `--id <id>` to update a page. A change of only title, tags or expiry makes no new version (D28).
- Page rules: relative asset paths only; scripts only from the allowed CDNs, fonts from Google Fonts; wrap browser storage in try/catch; outside images, media and fetch/XHR to outside sites are allowed (https only).
- Never put secrets in argv; use `--password-stdin`.
- On exit 3, run `pa whoami` once, then tell the user to run `pa login`.
- M5: when the user says they left feedback, run `pa comments <slug> --state open --json`, change the page, republish with `--id <slug>`, then `pa comments reply` and `resolve` per comment.
- M7: pages that need an API key use `window.pa.fetch("<secret-name>", path, init)`; never put keys in page files, argv or chat. Secret values come from the user via `pa secret set ... --value-stdin`.
- D43-D48: a page records audio with `pa.microphone.record()` and stores files with `pa.files.put()`; the agent fetches them with `pa files <slug> get`. Server storage is off by default: publish with `--allow files` and/or `--allow data`.
- Exit code table and what to do for each.
- Keep SKILL.md under ~120 lines; details in `references/`.
- Distributed by adding the folder as a Skillshare source (owner does this; not a build task).

---

## 14. Test approach

| Layer | How |
|---|---|
| Unit | table tests per package; `mem://` blobs; temp-dir SQLite |
| Ingest | malicious archives: `..`, absolute, symlink, huge, too many files; root-absolute URL warning |
| Markdown | golden files (GFM, footnotes, mermaid, front matter, raw HTML) |
| Auth | token hash/verify, revoked token, session expiry, grant epoch bump, rate limits, `Origin: null` rejected |
| API | `httptest` server, full publish/list/share/trash/restore/purge flows, idempotent re-publish, error codes |
| Content | `/embed/` routing, shell access matrix (`/page/`, `/full/`, `/embed/` agree), version paths, 404/410, exact CSP strings for sandbox on/off and sources claude/open/extra; assert `img-src`/`media-src`/`connect-src` include `https:` and `script-src`/`style-src`/`font-src` do not; EXTRA lands only in script/style/font; no cookies set |
| Isolation | request with `Origin: null` + session cookie to every non-GET API route returns 403 |
| Sweeper | fake clock: expire, idle off/on, purge after trash days, blob GC keeps referenced blobs, backup rotation |
| CLI | run against in-process server; assert stdout JSON shape and exit code per error class |
| Storage S3 | build tag `s3it`, runs against a local S3-compatible container (Garage), not in default `go test` |
| Image | `docker build`, size check, `docker run` + `curl /healthz` |
| Helm | `helm lint`, `helm template` with default and S3 values, `kubeconform -strict` |
| Release | `goreleaser check`, `goreleaser build --snapshot` |
| E2E | `scripts/e2e.sh`: run image with `PA_DEV=1`, create token via `pa admin`, publish HTML/MD/folder, fetch `http://localhost:8080/embed/<id>/`, share modes, rm/restore |
| Runtime (M4) | injection only into HTML, once, before `</head>` (or start of body); token verify, expiry, epoch bump; CORS preflight; SSE broker gets event on publish/rollback |
| Stats (M4) | HTML counts, assets do not; owner visits count (D25); uniques per day; flush |
| Expiring link (M4) | fake clock: grant and `/_pa/s/` rejected after `share_expires_at`, owner unaffected |
| Comments (M5) | anchor match on same version, re-anchor on new version, orphaned shown unhighlighted; postMessage handler rejects wrong `source`; CLI JSON |
| Viewer comments (M5) | setting off: `/_pa/comments` 403 and no UI; on: link/password/public viewers can post; rate limit; name length |
| Compare (M6) | golden files: added/removed words, moved paragraph, script/style text ignored, markup unchanged outside marks, added/removed files list, size limit note |
| Print (M6) | print view has no reload bar or comment UI, print CSS present, `window.print()` called once after load (runtime JS test in a DOM stub) |
| Data store (M7) | quota, value size, key rules, token required, CORS, purge cleanup |
| App bridge (D43, D48) | `/_pa/app/<id>` needs a page token. Browser check by hand (fake microphone): record, shell Stop, visitor prompt once per page, owner not asked |
| Feature switches (D47) | `data` and `files` off by default: page calls get 403 `not_enabled` until switched on; unknown feature rejected by API and CLI; owner API works either way |
| File storage (D45, D46) | page token can only PUT; name rules, empty file, per-file and per-page limit (413), per-page override and reset, owner list/get/delete/clear, blob GC keeps stored files, purge removes them; CLI `pa files`, `pa allow` |
| Proxy (M7) | SSRF: private IPs, DNS rebinding (resolve once, dial that IP), redirects re-checked; header strip; secret only on attached pages; rate limit; value never in API output or logs |

Gate for each task: `go vet ./...`, `go test ./...`, `gofmt` clean.

---

## 15. Page runtime (M4)

Base for live update, comments, data store and proxy.

- Injection: when `PA_RUNTIME=true`, every `text/html` response under `/embed/` gets one tag right after `<head>` (else prepended):
  `<script src="/_pa/assets/runtime-<hash>.js" data-pa-page="<id>" data-pa-version="<n>" data-pa-current="true|false" data-pa-token="<token>" data-pa-origin="<PA_PUBLIC_URL>" data-pa-comments="true|false"></script>`. `data-pa-comments` is `true` only when the page's `viewer_comments` setting is on; the runtime skips the viewer comment UI and its requests otherwise.
  HTML over 10 MB is served without injection.
- Page token: HMAC-signed `{page_id, version, share_epoch, viewer_kind (owner/link/password/public), exp (PA_PAGE_TOKEN_TTL)}`, base64url. Minted only after the access check passed. Rejected on bad signature, expiry, epoch mismatch or trashed page. The path token of `/embed/~<token>/` (section 8) is a different token with a different MAC domain; runtime endpoints reject it.
- Runtime endpoints (`/_pa/live`, `/_pa/data`, `/_pa/proxy`, `/_pa/comments`): auth = `Authorization: PA-Page <token>` (`?t=` only for SSE). Cookies ignored. CORS `Access-Control-Allow-Origin: *`, no credentials, allowed headers `Authorization, Content-Type, If-Match`, `OPTIONS` preflight 204, max-age 600.
- Runtime JS: vanilla, < 15 KB minified, embedded, content hash in the file name (D40), immutable cache. Exposes only `window.pa = {page, version, onUpdate, data, fetch, files, microphone}` (`data`/`fetch` from M7; `files`/`microphone` in sections 25 and 26).

## 16. Live update (M4)

- In-memory broker (single replica). Publish and rollback emit `{page_id, version}`.
- `GET /_pa/live/<id>?t=<token>`: SSE, event `version` with the new number, heartbeat every 25 s, max 200 open streams.
- Runtime connects only on current-version paths (`data-pa-current="true"`), when `PA_LIVE_UPDATE=true`.
- On a new version the page does not reload by itself (D20). Runtime shows a small bar at the top (shadow DOM, so page styles do not leak in): "Version N is available. Reload". Dismissable; a newer event shows it again.
- The stream sends the current version as its first event on connect. When the page becomes visible again (`visibilitychange`, `pageshow` from bfcache, `online`; debounced 300 ms) the runtime reopens the stream, so a version missed while a mobile tab was frozen still shows the bar. A bar dismissed for version N does not return for N.

## 17. View counts and expiring share link (M4)

View counts:
- Counted: 200 responses for `.html` files under `/embed/` (assets and HEAD not counted). The owner's own visits count too (D25).
- Uniques: sha256(daily random salt + client IP + user agent), kept in memory per page per day; salt never stored, so uniques are approximate across restarts (documented).
- Counters flushed to `page_views_daily` and `pages.views_total` every 60 s and on shutdown. Same path updates `last_viewed_at`.
- Sweeper deletes daily rows older than 400 days.
- `Page` gains `views_30d, views_total, last_viewed_at`. Gallery list: views column, sort by updated (default), created (D54), last viewed, views, views in 30 days, page size, total disk size, title or expires soonest (D57). `pa stats`.

Expiring share link:
- `share_expires_at` applies to `link` mode only; set with `expire` on the share API; switching mode clears it; `rotate` keeps it unless a new one is given.
- After expiry: `/_pa/s/` shows a 410 "link expired" page; existing link grants are rejected; owner unaffected; page stays in link mode so the owner can extend it.
- Gallery details shows and edits it.

## 18. Comments on text (M5)

- Who can comment: owner (gallery) and agents (CLI) always. Share-link viewers (link, password, public modes) only when the page setting `viewer_comments` is on; off by default (D19).
- Anchor JSON (W3C Web Annotation selectors): `{"path":"index.html","quote":{"exact","prefix","suffix"},"position":{"start","end"}}`, prefix/suffix 32 chars. `anchor: null` = whole-page comment.
- Threads: one level (replies point to a root comment).
- Review screen `/review/<slug>[?v=n]` redirects to `/page/<slug>?comments=1` (D33); the comments panel lives in the page shell (section 24). Panel polls `GET .../comments?since=` every 10 s.
- Runtime review mode (when `_pa=review`, or when the shell sends `pa:anchors` with `select:true`; framed only): shows a "Comment" button on text selection; posts `{type:"pa:select", anchor}` to `parent` with target origin `data-pa-origin`. Parent accepts messages only when `event.source === iframe.contentWindow`. Parent sends anchors back with `{type:"pa:anchors"}`; runtime highlights matches.
- Re-anchoring on later versions: text-quote search with prefix/suffix; no match = shown as "orphaned" in the panel list, without highlight. Computed client-side; server stores the original anchor and `version_number`.
- Viewer comments (setting on): runtime adds a floating "Comment" button and a form inside the page (shadow DOM). Viewer enters a display name (max 40 chars, kept for the session in memory) and the note. Viewers see all comments and replies on the page and can reply (D26): `GET /_pa/comments/<id>` lists them, `POST /_pa/comments/<id>` `{body, parent_id?, anchor?}` adds one; both need the page token; `author_kind=viewer`. Viewers cannot resolve, edit or delete. Rate limit 10 posts per hour per IP per page. Owner can delete any comment. Setting off: both endpoints 403.
- Agent loop: `pa comments <slug> --state open --json` returns `quote` and `path` so the agent knows what each note refers to; reply and resolve by id. No push to the agent; it reads on its next turn.

## 19. Version compare and print export (M6)

No headless browser, no extra container (D21, D22). Both run in the viewer's own browser.

Compare (D21, Confluence-style):
- URL `/embed/<id>@<a>~<b>/...` (shell link `/page/<id>@<a>~<b>`): serves version b's files; every HTML file (incl. rendered Markdown) is replaced by a marked copy. Relative assets load from b. Same access rules as version paths.
- `internal/diff`: parse both HTML files with `x/net/html`; collect visible text nodes in document order (skip `script`, `style`, `template`, `noscript`); word-level diff (diffmatchpatch on word tokens); in b's tree wrap added words in `<ins class="pa-add">` and insert removed words as `<del class="pa-del">` at the matching spot. Markup outside marks is unchanged.
- Limits: only text changes are marked; changes to attributes, styles or images are not (shown as "layout changed" when the text is equal but the HTML differs). HTML over `PA_DIFF_MAX_KB` shows a note instead of marks.
- Injected `/_pa/assets/diff-<ver>.css|js`: added = green background, removed = red with strike-through; fixed top bar (shadow DOM): "Compare vA to vB", +N / -M words, previous/next change, list of added/removed/changed files.
- Results cached in memory (LRU, 64 entries) by `(version a, version b, path)`; versions are immutable.
- Gallery details: pick two versions, "Compare" opens the URL. API summary and `pa compare` as in sections 4 and 10.

Print export (D22):
- `?_pa=print` on any `/embed/` URL (also `@n`); print link = `/embed/<id>/?_pa=print`. On a shell URL it redirects (301) to the `/embed/` form: server injects `/_pa/assets/print-<ver>.js|css` (independent of `PA_RUNTIME`), no reload bar, no comment UI.
- Print CSS: sane margins, `print-color-adjust: exact`, avoid breaks inside `pre`, `img`, `figure` (not `table`/`tr`: a row taller than a page would leave page 1 blank), animations and transitions off so content shows in its final state, `html`/`body` not height-clipped; Markdown template gets the same rules.
- Script waits for `load`, `document.fonts.ready` and Mermaid rendering, then settles (all images decoded with a 3 s limit each, DOM quiet for 300 ms, two animation frames, 500 ms pause, whole wait capped at 8 s), swaps `<marquee>` for static blocks, then calls `window.print()` once (allowed by `allow-modals` in the locked frame). User picks "Save as PDF" in the browser dialog.
- Gallery details: "Print / save as PDF" button opens the print view in a new tab. `pa export` opens the same URL.

## 20. Page data store (M7)

One shared key-value store per page (D23), shared across its versions; no per-viewer data. Anyone who can view the page can read and write; owner can view, edit and clear it.

- Runtime: `pa.data.get(key)`, `pa.data.set(key, value)`, `pa.data.delete(key)`, `pa.data.list(prefix)`; JSON values; promises.
- Endpoints: `GET/PUT/DELETE /_pa/data/<id>/<key>`, `GET /_pa/data/<id>?prefix=`. ETag = `updated_at`; `If-Match` optional, 412 on mismatch.
- Key `^[A-Za-z0-9._:-]{1,128}$`. Limits `PA_DATA_MAX_VALUE_KB`, `PA_DATA_MAX_KB_PER_PAGE` (413 `quota_exceeded`). 60 writes per minute per IP per page.
- Owner side: API, `pa data`, data panel on the gallery details page.
- Off by default per page since D47: the page needs the `data` switch (`pa allow <slug> data`), else its calls get `403 not_enabled`. Pages that already held data were switched on.

## 21. Secret-hiding proxy (M7)

- Secrets encrypted with AES-256-GCM, key = HKDF-SHA256(`PA_SECRET_KEY`, "pa-secrets-v1"). Changing `PA_SECRET_KEY` makes them unreadable (README: set them again).
- Injection: header `inject_name: inject_template` with `{{value}}` (e.g. `Authorization: Bearer {{value}}`), or query parameter `inject_name`.
- `ANY /_pa/proxy/<id>/<name>/<rest>` with page token:
  - owner only (D24): page token must have `viewer_kind=owner` (minted only when the visit was authenticated by the owner session), else 403 `owner_only`. Shared viewers never reach the upstream with the key.
  - secret must exist and be attached to the page.
  - target = `upstream_base` + cleaned `<rest>` + query; must stay under `upstream_base`; https only.
  - resolve host once, reject private, loopback, link-local and metadata addresses unless `PA_PROXY_ALLOW_PRIVATE=true`; dial the checked IP; redirects not followed (returned to the page).
  - request headers allow-list: `Content-Type, Accept, Accept-Language, If-None-Match, If-Modified-Since`; body up to `PA_PROXY_MAX_MB`; timeout `PA_PROXY_TIMEOUT`.
  - response headers allow-list: `Content-Type, Content-Length, ETag, Cache-Control, Last-Modified`; `Set-Cookie` dropped; CORS `*`.
  - rate limit per secret `rate_per_min` (default 60), 429.
- Logs: upstream host and status only; never the value or upstream query.
- Runtime: `pa.fetch(name, path, init)`. Gallery `/secrets` page: list, create, attach to pages, delete.

---

## 22. Pending questions

None. All product choices are settled in `docs/decisions.md` (D1-D26).

---

## 23. Build tasks (ordered milestones, one coder brief per task)

Order: M1 then M2; M3 can run beside M2. M4 needs M1-M3. M5 and M7 need M4. M6 needs M3 only. Every milestone ends usable on its own.

### M1 Core server (14)

| # | Task | Depends | Done when |
|---|---|---|---|
| T1 | Scaffold: `go.mod`, `cmd/pa` dispatch, package dirs, Makefile (`build`, `test`, `lint`, `image`), `pa version` | | `make test` green |
| T2 | `internal/config`: env parsing, defaults, validation (section 11) | T1 | tests for every required/invalid case |
| T3 | `internal/db`: open (WAL, busy timeout), embedded migrations, schema 0001, query funcs | T1 | migration + CRUD tests |
| T4 | `internal/blob`: Store interface, gocloud impl for file/s3/mem, seekable reader | T1 | tests on mem + file; `s3it` test file |
| T5 | `internal/ingest`: tar.gz unpack, validation, kind/entry/title, content types, manifest hash, blob writes, absolute-URL warning | T3,T4 | malicious-archive tests |
| T6 | `internal/markdown`: goldmark setup, template, chroma CSS, vendored mermaid embed, hook into ingest | T5 | golden tests |
| T7 | `internal/auth` part 1: tokens, argon2id, `pa admin token create`, `pa admin hash-password`, Bearer middleware | T3 | tests |
| T8 | `internal/auth` part 2: owner login, sessions, Origin check (rejects `null`), rate limiter | T7 | tests |
| T9 | `pa serve` skeleton: path router (section 2 table), `/healthz`, `/readyz`, slog, graceful shutdown | T2,T3,T4 | httptest routing tests |
| T10 | API publish + pages list/get/versions/archive | T5,T6,T7,T9 | idempotency + error-code tests |
| T11 | API patch, rollback, share, trash/restore/purge, tokens endpoints | T10,T8 | flow tests |
| T12 | Content serving: `/embed/<id>[@n]/` resolution, 404/410, locked-frame + source CSP from config, other headers, `/_pa/assets/` | T9,T10 | exact-header + routing tests |
| T13 | Viewer access: owner session on `/page/`, `/full/`, `/embed/`, `/_pa/s/`, `/_pa/login/`, grant cookie, epoch, no-oracle redirects | T8,T12 | access matrix tests per mode |
| T14 | Sweeper: expire, idle, purge, blob GC, sessions, backup, `last_viewed_at` throttle | T11,T12 | fake-clock tests |

### M2 Agent path + deploy (9)

| # | Task | Depends | Done when |
|---|---|---|---|
| T15 | CLI core: config file, flags/env, HTTP client, retries, JSON/human output, exit code mapping, `login`, `whoami` | T10 | exit-code tests |
| T16 | CLI `publish` (packing, flags, stdin password, warnings) | T15 | tests vs in-process server |
| T17 | CLI remaining core commands (section 10 main table) | T15,T11 | tests per command |
| T18 | Dockerfile, multi-arch build, size check | T9 | image < 30 MB, `/healthz` ok |
| T19 | Helm chart (section 12), single host, optional Certificate | T18 | lint, template, kubeconform pass |
| T20 | Release: `.goreleaser.yaml` + GitHub Actions on tag; `go install` path documented | T17 | `goreleaser check` + snapshot build pass |
| T21 | Skill `skills/personal-artifacts` (section 13, core parts) | T17 | SKILL.md + references; reviewed against CLI help |
| T22 | `scripts/e2e.sh` end-to-end | T18,T17 | script passes locally |
| T23 | README: install (releases, `go install`), bootstrap (secret, token), backup restore, DNS/cert, sandbox and source settings | T19,T20 | reviewed |

### M3 Gallery (2)

| # | Task | Depends | Done when |
|---|---|---|---|
| T24 | Gallery part 1: layout, login/logout, list with search/tag/account filters (card grid with previews, D37), embedded assets, CSP | T8,T11 | handler tests; screenshot |
| T25 | Gallery part 2: details page (versions, rollback, share, expiry, tags), trash, tokens pages | T24 | handler tests; screenshots |

### M4 Page runtime: live update, view counts, expiring link (4)

| # | Task | Depends | Done when |
|---|---|---|---|
| T26 | Migration 0002; `internal/runtime`: HTML injection, page token, CORS/preflight helper, runtime JS skeleton (`pa.page`, `pa.version`) | M1-M3 | runtime tests (section 14) |
| T27 | Live update: broker, `/_pa/live` SSE, runtime reload bar (D20) | T26 | broker + SSE tests; screenshot of bar |
| T28 | View counts (owner visits included, D25): counter, flush, retention, stats API, `pa stats`, gallery column/sort | T26 | stats tests |
| T29 | Expiring share link: share API `expire`, access check, 410 page, CLI flag, gallery field, skill/cli.md update | T26 | fake-clock tests |

### M5 Comments (4)

| # | Task | Depends | Done when |
|---|---|---|---|
| T30 | Migration 0003; comments API (section 4 table) | M4 | API flow tests |
| T31 | Review view `/review/<slug>` + runtime review mode (selection, postMessage, highlight, re-anchor) | T30 | anchor tests; screenshots |
| T32 | CLI `pa comments` commands; skill `references/feedback.md` | T30 | CLI JSON + exit-code tests |
| T33 | Viewer comments (D19, D26): `viewer_comments` setting in share API, `pa share --comments`, gallery toggle; `/_pa/comments` list + post with page token; in-page comment UI showing all comments with reply | T31 | viewer-comment tests; screenshot |

### M6 Compare + print export (3)

| # | Task | Depends | Done when |
|---|---|---|---|
| T34 | `internal/diff`: HTML text diff with `ins`/`del` marks, file status list, size limit | M3 | golden tests |
| T35 | Compare: `/embed/<id>@a~b/` route, LRU cache, diff assets + top bar, compare API, gallery picker, `pa compare`, skill update | T34 | handler + CLI tests; screenshot |
| T36 | Print export: `?_pa=print` injection, print CSS (also Markdown template), gallery button, `pa export`, skill update | M3 | print tests; screenshot of print preview |

### M7 Page services: data store + secret proxy (4)

| # | Task | Depends | Done when |
|---|---|---|---|
| T37 | Migration 0004; `internal/datastore`: `/_pa/data` endpoints, limits, runtime `pa.data` | M4 | data store tests |
| T38 | Owner data access: API, `pa data`, gallery data panel; skill `references/runtime.md` (data part) | T37 | API + CLI tests |
| T39 | Secrets: encryption, API, `pa secret`, gallery `/secrets` | T37 | crypto + API tests; value never returned |
| T40 | Proxy (owner only, D24): `/_pa/proxy`, SSRF guard, header rules, rate limit, runtime `pa.fetch`, skill update | T39 | proxy tests (section 14) incl. non-owner token gets 403 |

Total: 40 tasks. None wait on an answer.

Parallel lanes in M1 after T3/T4: {T5,T6}, {T7,T8}; after T12: {T13}, {T14}. M2 and M3 in parallel. After M4: M5, M6, M7 in parallel.

---

## 24. Page shells: framed view, full page, embed (D31-D33)

Addresses (`<seg>` = `<id>`, `<id>@n` or `<id>@a~b`):

| Path | What |
|---|---|
| `/page/<seg>` | framed shell: 44px bar + page in an iframe. Canonical link (API `url`, `pa publish`, gallery Open, `pa open`, login `next`, secret-link landing) |
| `/full/<seg>` | full-page shell: page edge to edge, round menu button top right |
| `/embed/<seg>/...` | bare content (sections 8, 15 to 19); what the frame loads |

- All three use the same access rules and redirect matrix (section 7). Nothing about the page (title) is written before the check passes. Shells set no cookie, `Cache-Control: private, no-cache`, `Vary: Cookie`, `X-Robots-Tag: noindex, nofollow`.
- Shell is a gallery-origin page: gallery CSP and headers (section 8), own JS/CSS at `/_pa/assets/shell-<hash>.js|css` (D40). Only `/embed/` and `/_pa/` skip the gallery headers.
- `?v=n` (positive int, only when seg has no `@`) shows version n; invalid is ignored. Frame src = `/embed/<frameSeg>/<sub>`, so old deep links (`/page/x/about.html`) load `/embed/x/about.html` in the frame. Old `?_pa=...` on a shell URL: 301 to `/embed/<seg>/<sub>?<query>`.
- Bar, everyone (D33): title, version pill, Comments (if allowed), Print (`/embed/<id>/?_pa=print`), Copy embed link, "Full page" (right-most, D32). Owner also: Overview, Share (private/link/password/public, expiry, viewer comments), Versions (open, roll back, compare), Trash, Details.
- Full page: round menu with the same actions plus "Framed view" (D32).
- Phones (width <= 700px, D34-D36): every action stays reachable, tap targets are 44px, inputs 16px (no iOS zoom), `viewport-fit=cover` with safe-area insets.
  - Bar (D34): logo that opens the overview (owner, D55), title, version pill (owner: opens Versions), Comments, and a "more" menu with Print, Copy embed link, Full page and (owner) Share, Versions, Trash, Details. Full page keeps its round menu button.
  - Comments (D35): bottom sheet (60% of the visible height); the composer is one line until tapped, then it grows (name, text, Send) to a tall sheet. The sheet follows `visualViewport` (and the viewport meta has `interactive-widget=resizes-content`), so Send stays above the keyboard. Share and Versions open as bottom sheets too.
  - Selection (D36): on a touch screen (`pointer: coarse`) the runtime draws no floating button; it posts `pa:selection` (anchor or null) and the shell shows a "Comment on selection" bar at the bottom while text is selected. The native selection menu stays.
- Comments panel (right side; overlay on full page): owner uses `/api/v1/pages/<id>/comments` (list, add, reply, resolve, reopen, delete). Viewer (when `viewer_comments` is on) uses `/_pa/comments/<id>` with a page token minted for the shell after the access check; viewer can add and reply only. Polls every 10 s while open. `?comments=1` opens it at start. The in-frame floating viewer comment UI is off inside a frame.
- postMessage: shell accepts messages only when `event.source` is the frame window. `pa:navigate` is accepted only for same-origin paths under `/embed/<id>/` (also `@n`, `@a~b`) or `/embed/~<the frame's own path token>/<id>/`; for non-public pages the frame `src` is the tokenized path (section 8). The runtime relays same-page link clicks (clean or tokenized) to the shell, which sets `iframe.src`: a same-site navigation that carries the owner cookie, so owner powers (secret proxy) survive moving between files. If the relay is unavailable the frame follows the link itself. A deep link keeps its query (minus the shell's own `v`) on the frame URL. Print opens `/embed/<id>/?_pa=print` top level: clean URL, 302 to a tokenized path. Shell posts `pa:anchors` (with `select` = comments allowed) on every frame load.
- Files (owner, D45): a Files button (bar, full-page menu, phone "more" menu) opens the file explorer, section 26.

---

## 25. App bridge, device features and server feature switches (D43, D47, D48)

Browsers refuse the microphone in the locked frame (opaque origin), whatever `allow` or `Permissions-Policy` says. So the app shell does it for the page.

- Protocol (postMessage): frame to shell `{type:'pa:call', id, method, args, token}`; shell to frame `{type:'pa:result', id, ok, value|error}` and `{type:'pa:event', event, data}`. `error` = `{name, code, message}`.
- The shell accepts a call only from the frame window. Before it acts it asks `GET /_pa/app/<id>` with the page token from the call; a bad token is `not_allowed`. A public page's token can be read by any site, so the token alone does not prove who calls: once the frame has moved on its own (a link to another site, back/forward; not a `pa:navigate` load or the reload bar, which sends `pa:reload` first) the shell asks everybody every time, the owner too, and does not remember the answer, until the shell page is loaded again.
- Works in `/page/` and `/full/`. On a bare `/embed/` link there is no shell: calls reject with `no_app`. The shell answers every call at once with `{type:'pa:ack', id}`; no ack within 3 seconds (the page is embedded in another site) is also `no_app`.
- Device features (microphone; later camera, location) have no page setting (D47). The app asks a visitor once per page with its own prompt ("This page wants to use your microphone. Allow?"), remembered in the shell's `localStorage` per page and feature; the owner is not asked (D48). The browser's own prompt still comes first time per server.
- Server feature switches (D47): `pages.allow`, a list; known values `data` (`pa.data`, section 20) and `files` (`pa.files`, section 26); empty by default. Set with publish `--allow`, `pa allow`, `PATCH /api/v1/pages/{slug}` or the settings page. Unknown names: `422`. A page call to a feature that is off: `403 not_enabled`. The owner's API and CLI are not switched. The migration turns `data` on for pages that already hold data.
- Microphone: `pa.microphone.record({maxSeconds})` (default 600, max 3600) resolves when recording runs, with `{mimeType, done, stop(), cancel()}`. `stop()` and `done` give the audio `Blob`. The shell shows a recording pill with a timer and Stop to every visitor while it records; a frame load cancels the recording. One recording at a time (`busy`).
- Error codes: `no_app`, `not_allowed` (not a call from this page), `denied` (visitor or browser refused), `busy`, `not_supported`, `cancelled`, `not_recording`.

## 26. Page file storage and file explorer (D45, D46)

Binary files a page stores at run time (a recording, an upload). One store per page, shared across its versions.

- Runtime: `pa.files.put(name, data, {type})`; data = Blob, File, ArrayBuffer, typed array or string; resolves with `{name, size, content_type, created_at, updated_at}`. Same name overwrites.
- Off by default: the page needs the `files` switch (D47), else `403 not_enabled`.
- Endpoint: `PUT /_pa/files/<id>/<name>` with a page token; any other method `405`. Page code cannot read, list or delete (owner only, D45).
- Name `^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$` (422 `invalid_name`); empty body 422 `invalid_body`. 60 writes per minute per IP per page.
- Limits (D46): per file and per page, in MB. Server defaults `PA_FILES_MAX_FILE_MB` (5) and `PA_FILES_MAX_MB_PER_PAGE` (100); per page override in `pages.files_max_file_mb` / `files_max_page_mb` (NULL = default; max 102400). Over a limit: 413 `quota_exceeded`. At most 10000 files per page (413 `quota_exceeded`).
- Abuse bounds for page uploads (a public page's token is in anybody's hands): per page at most twice its page limit in upload bytes per hour, because a replaced file's old blob stays on disk until blob GC; at most 8 page uploads at once server-wide; a body deadline of one minute plus the time for the largest allowed file at 100 KB/s. Over a bound: 429 `rate_limited`. The owner's API and CLI are not bounded this way.
- Storage: content-addressed blobs like page files; table `page_files`; blob GC counts them as references; purging the page removes them.
- Owner: API (section 4), `pa files` (list, get, put, rm, clear, limit). Downloads are always attachments (`Content-Disposition: attachment`, `CSP: sandbox`, nosniff): the content came from page code, so it is never rendered on the app origin.
- File explorer (shell, owner): "Page files" (files of the shown version: path, size, entry mark, link to open) and "Stored by the page" (name, size, date, download, audio player for audio, Delete), with usage against the page limit and a link to the settings page.
- Settings page: size of the page and of the stored files, panel "Server storage" (switches Data store and File storage, limits with "default"), table of stored files. Overview cards show the page size. Both also show the total size of all versions (D56).
