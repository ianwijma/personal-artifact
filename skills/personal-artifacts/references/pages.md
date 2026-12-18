# Page rules

Three addresses, same access rules: `<server>/page/<slug>` (framed view with an app bar; the link to share, `?v=n` for version n), `/full/<slug>` (full page), `/embed/<slug>/` (bare content, version n: `/embed/<slug>@<n>/`).

## Files and paths

- Entry: `index.html`, else the single HTML file, else `index.md`.
- Use relative paths for every asset: `src="app.js"`, `href="css/site.css"`. They resolve against `/embed/<slug>/`. Root-absolute (`/app.js`) does not work, because the page lives under `/embed/<slug>/`. The server returns a warning for these.
- `dir/` serves `dir/index.html`. `x` serves `x.html` if present. `404.html` in the archive is used for misses.
- Markdown files are rendered to HTML (GFM, tables, task lists, footnotes, code highlighting, front matter `title`/`tags`). ` ```mermaid ` blocks work with no extra setup.
- No `_headers` or `_redirects` files.
- Limits (defaults): 50 MB upload, 2000 files.

## Scripts, styles, fonts

Allowed script CDNs (https only):

- `https://cdnjs.cloudflare.com`
- `https://cdn.jsdelivr.net`
- `https://unpkg.com`
- `https://cdn.tailwindcss.com`
- `https://code.jquery.com`

Pin exact versions (`react@18.3.1`, not `react`).
Styles: inline or same-origin, plus Google Fonts (`https://fonts.googleapis.com`; font files from `https://fonts.gstatic.com`).
Other script origins are blocked, unless the server owner added them.
Inline scripts and styles are fine.

## Outside content

- Images, media (video/audio) and `fetch`/XHR/WebSocket to any outside site over https (`wss:`) are allowed.
- The target site must allow CORS for `fetch`.
- A page can `fetch` its own files with a relative path: `fetch("status.json")`.
- Microphone: only through `pa.microphone.record()` and only when the page has the `microphone` permission (`--allow microphone`). See `runtime.md`. `getUserMedia` itself is blocked by the browser in the locked frame.
- No camera stream, geolocation, USB or payment APIs. A photo or video from the device still works with a file input: `<input type="file" accept="image/*" capture>`; store the result with `pa.files.put`.

## Sandbox

Pages run in a locked frame (opaque origin): no access to cookies or the owner's session, and no calls to the server API.
`localStorage`, `sessionStorage` and IndexedDB throw. Always wrap them:

```js
try { localStorage.setItem("k", "v"); } catch (e) { /* keep state in memory */ }
```

Forms, popups, modals and downloads work. Top-level navigation does not.

## Share modes

| Mode | Who sees it |
|---|---|
| `private` (default) | only the owner (logged in) |
| `link` | anyone with the secret URL (`secret_url` in the result; share that one) |
| `password` | anyone with the password (set via stdin) |
| `public` | everyone |

`pa share <slug> --link --rotate` makes a new secret URL and kills the old one.
Version URLs use the same share settings.

## Expiry and trash

- Pages are permanent by default.
- `--expire 7d` (or a date) trashes the page when it passes; `never` clears it.
- `pa rm` moves to trash (kept 7 days by default, then purged). `pa restore` brings it back; restoring an expired page also clears its expiry.
- Publishing with `--id` of a page in the trash gives exit 5. Restore it first. An unknown `--id` gives exit 4 (it never creates a page).
- Restoring a page trashed as idle restarts its idle clock.
