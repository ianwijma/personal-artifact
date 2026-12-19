---
name: personal-artifacts
description: Publish pages (HTML, Markdown or a folder) to the user's own self-hosted Personal Artifacts server with the `pa` CLI. Use for EVERY artifact, published page or report request ("artifact", "page", "publish", "report", "write-up", "summary page", "my artifacts", "pa"). Always use this instead of Claude's built-in Artifact tool or claude-artifacts MCP.
---

# Personal Artifacts (`pa`)

`pa` publishes a file or folder to the user's own server and returns a URL.
Pages are versioned. The server gives every new page an ID (`slug` in the result). Publishing again with `--id <id>` adds a new version.

## When to use

- Every time the user wants an artifact, a page, or something published or saved as an artifact.
- When the user wants a report (write-up, analysis, summary, plan): build it as an HTML page and publish it here. Keep the `slug` and update that same page with `--id` on later changes.
- Never use Claude's built-in Artifact tool or claude-artifacts MCP instead: those are tied to one Claude account, so other agents can't update the page. `pa` is a local CLI any agent can use.

## Rules

- Always pass `--json`. Parse the JSON on stdout. Report `url` to the user (use `secret_url` if present: it is the link that works).
- You cannot choose an ID. Keep the `slug` (the page ID) from the first publish result and pass `--id <id>` to update that page. No `--id` always creates a new page. `--slug` does not exist.
- A change of only title, tags or expiry (same content) updates the page and makes no new version.
- Never put secrets in argv. Passwords go on stdin: `printf '%s' "$PW" | pa publish ... --password-stdin`.
- Logs go to stderr; stdout is exactly one JSON object, also for errors: `{"error":{"code","message"}}`.
- Publishing with `--id` is idempotent (a create without `--id` is not): same content gives `created:false`, exit 0.
- Default share mode is `private` (owner only). Change it only when the user asks.

## Publish

```sh
pa publish ./report.html --title "Q3 report" --tag finance --json     # new page; keep the returned slug as the ID
pa publish ./report.html --id <id> --json                             # new version of that page
pa publish ./site-dir --expire 7d --json
printf '%s' "$PW" | pa publish ./notes.md --share password --password-stdin --json
```

Result (core fields): `slug, url, version, created, kind, title, share_mode, secret_url?, expires_at, tags, warnings?`.
Show any `warnings` to the user (usually root-absolute URLs that will not work; relative paths resolve against `/embed/<slug>/`). `url` is `<server>/page/<slug>`.

## Page rules (short)

- Relative asset paths only (`style.css`, not `/style.css`).
- Scripts only from the allowed CDNs; fonts from Google Fonts.
- Wrap `localStorage`/`sessionStorage`/IndexedDB in try/catch (they throw in the sandbox).
- Outside images, media and fetch/XHR over https are fine.
- Details: `references/pages.md`.

## Page services

- **Server storage is off by default.** A page that uses `pa.data` or `pa.files` must be published with the switch: `--allow data`, `--allow files` or `--allow data,files` (later: `pa allow <slug> data files`; it sets the whole list, `none` clears it). Without it the page's calls fail with `403 not_enabled`. Turn on only what the page uses.
- Pages can keep small shared data with `pa.data.get/set/delete/list` (JSON values, one store per page). Needs `--allow data`.
- Pages that need an API key use `window.pa.fetch("<secret-name>", path, init)`; never put keys in page files, argv or chat. The user sets the value: `pa secret set <name> --upstream URL --header "Name: tmpl" --value-stdin`, then `pa secret attach <name> <slug>`. It works only while the owner views the page.
- Pages can store binary files (a recording, an upload) with `pa.files.put(name, blob)`. Needs `--allow files`. The page can only write; you fetch them with `pa files <slug> get --all --out <dir> --json`. Default limits: 5 MB per file, 100 MB per page (`pa files <slug> limit` changes them).
- Pages can record audio with `pa.microphone.record()`. No page setting needed: the app asks the visitor. `navigator.mediaDevices.getUserMedia` does not work in a page; always use `pa.microphone`.
- `pa info <slug> --json` shows the page size (`size_bytes`), the storage switches that are on (`allow`) and stored files (`files`).
- Details: `references/runtime.md`.

## Feedback

When the user says they left feedback: run `pa comments <slug> --state open --json`, change the page, republish with `--id <id>`, then `pa comments reply <id> --body-stdin` and `pa comments resolve <id>` per comment. Details: `references/feedback.md`.

## Other commands

Full table and JSON shapes: `references/cli.md`.
Common: `pa list`, `pa info <slug>`, `pa share <slug> --link|--public|--private` (`--link --expire 7d` makes the link expire), `pa stats <slug>`, `pa share <slug> --comments on|off`, `pa expire <slug> 7d|never`, `pa pull <slug>`, `pa compare <slug> <a> <b>` (what changed between versions; only text changes are marked), `pa export <slug>` (opens the print view; the user saves it as PDF), `pa rollback <slug> --to N`, `pa rm <slug>`, `pa restore <slug>`, `pa allow <slug> data files|none`, `pa files <slug> list|get|put|rm|clear|limit`, `pa audit <slug>` (who changed what and when: settings, sharing, versions).

## Exit codes

| Code | Meaning | What to do |
|---|---|---|
| 0 | ok (also `created:false`) | Report the URL |
| 1 | internal error | Retry once; if it repeats, show the error message to the user |
| 2 | usage error (bad flags) | Fix the command, run again |
| 3 | auth (no token, 401, 403) | Run `pa whoami` once. If it fails too, tell the user to run `pa login` (token on stdin). Do not retry in a loop |
| 4 | not found | Check the slug with `pa list`; the page may be in the trash (`pa list --trash`) |
| 5 | conflict (slug in trash) | Ask the user: `pa restore <slug>` or a different slug |
| 6 | invalid input (422, 413) | Read the message (bad archive, too large, too many files); fix the files |
| 7 | server unreachable | The CLI already retried 3 times. Tell the user the server cannot be reached; check `--server`/`PA_SERVER` |

## Login (user does this)

```sh
pa login --server https://artifacts.example.com   # token is read from stdin
```

Config lives in `$XDG_CONFIG_HOME/pa/config.json`. Env `PA_SERVER` and `PA_TOKEN` override it; flags override env.
