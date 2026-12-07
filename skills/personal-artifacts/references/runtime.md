# Page runtime services: `window.pa.data` and `window.pa.fetch`

Every published HTML page gets a small script that exposes `window.pa`. Use it when the page needs to remember things (data store) or call an API that needs a key (proxy). No build step, no keys in page files.

## Data store: `pa.data`

One shared key-value store per page, shared by all versions of the page and by everyone who can view it. There is no per-viewer data: do not store anything private in it.

```js
await pa.data.set('todo:1', { text: 'buy milk', done: false }); // any JSON value
const v = await pa.data.get('todo:1');       // the value, or undefined if the key does not exist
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

Added with the secret proxy; see the section below once it is available.
