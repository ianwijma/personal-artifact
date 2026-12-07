# Page runtime services: `window.pa.data` and `window.pa.fetch`

Every published HTML page gets a small script that exposes `window.pa`. Use it when the page needs to remember things (data store) or call an API that needs a key (proxy). No build step, no keys in page files.

## Data store: `pa.data`

One shared key-value store per page, shared by all versions of the page and by everyone who can view it. There is no per-viewer data: do not store anything private in it.

```js
await pa.data.set('todo:1', { text: 'buy milk', done: false }); // any JSON value
const v = await pa.data.get('todo:1');       // the value, or undefined if the key does not exist (no console error)
const rows = await pa.data.list('todo:');    // [{key, value, updated_at}] sorted by key; prefix optional
await pa.data.delete('todo:1');
```

- Keys: `[A-Za-z0-9._:-]`, 1 to 128 characters.
- Values: JSON, up to 64 KB each; about 1 MB per page (server settings). Too much rejects with an Error with `.status === 413` and `.code === 'quota_exceeded'`.
- Writes are limited to 60 per minute per visitor per page (`.status === 429`).
- Not a database: last write wins, no transactions. Good for counters, checklists, small settings, votes.
- Always handle rejection (`try/catch` or `.catch`). The page also works without `pa` (for example opened as a local file): check `if (window.pa && pa.data)` first.

The owner sees and edits the data on the gallery details page, or with the CLI:

```sh
pa data <slug> list --json
pa data <slug> get <key> --json
printf '%s' '{"done":true}' | pa data <slug> set <key> --value-stdin --json
pa data <slug> rm <key> --json
pa data <slug> clear --json
```

## Proxy: `pa.fetch`

For APIs that need a key. The page never holds the key: the server adds it.

```js
const res = await pa.fetch('github', '/repos/owner/repo/issues?state=open', { headers: { Accept: 'application/json' } });
if (!res.ok) { /* 403 owner_only, 404 not attached, 429 rate limit, 502 upstream down */ }
const issues = await res.json();
```

- `pa.fetch(name, path, init)`: `name` is the secret's name, `path` is appended to the secret's `upstream_base` (it cannot leave it), `init` is like `fetch` (`method`, `body`, and the headers `Content-Type`, `Accept`, `Accept-Language`, `If-None-Match`, `If-Modified-Since`; other headers are dropped). Returns a normal `Response`.
- Works only while the owner views the page logged in. Shared viewers (link, password, public) get `403 owner_only`, so build the page to cope: show a "needs the owner" note, or use `pa.data` for what viewers need.
- The secret must exist and be attached to this page. The user does that, you never see the value:
  ```sh
  printf '%s' "$KEY" | pa secret set github --upstream https://api.github.com --header "Authorization: Bearer {{value}}" --value-stdin
  pa secret attach github <slug>
  ```
  Query-parameter keys: `--query api_key` instead of `--header`. Optional `--rate N` (calls per minute, default 60).
- Upstreams must be https and public addresses. Redirects are not followed. Response headers other than `Content-Type, Content-Length, ETag, Cache-Control, Last-Modified` are dropped; cookies never reach the page.
- Ask the user to run the `pa secret set` line themselves (the key must not pass through chat or argv). Never write a key into page files.
