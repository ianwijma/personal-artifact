# Page runtime services: `window.pa`

Every published HTML page gets a small script that exposes `window.pa`. No build step, no keys in page files.

| Need | Use | Page switch |
|---|---|---|
| Remember small JSON data | `pa.data` | `--allow data` |
| Store a binary file (recording, upload) | `pa.files.put` | `--allow files` |
| Record audio | `pa.microphone.record` | none (the app asks the visitor) |
| Call an API that needs a key | `pa.fetch` | none (`pa secret attach`) |

## Server storage switches

Anything that stores things on the server is **off by default**, one switch per feature and per page. Turn on only what the page uses, at publish or later:

```sh
pa publish ./page --allow data,files --json   # also works with --id; without --allow the switches stay as they are
pa allow <slug> data files --json             # sets the whole list; `pa allow <slug> none` turns all off; `pa allow <slug>` shows it
```

- `data` = `pa.data`, `files` = `pa.files`.
- Off: the page's calls reject with `.status === 403`, `.code === 'not_enabled'`.
- The owner can also set the switches on the settings page. `pa data` and `pa files` (owner side) always work.
- Features that only use the visitor's device (microphone) have no switch.

## Data store: `pa.data`

Needs the `data` switch (`--allow data`).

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

## File storage: `pa.files`

Needs the `files` switch (`--allow files`).

For binary files the page makes at run time: a recording, a photo, an upload. One store per page, shared by all versions.

```js
const info = await pa.files.put('note-' + Date.now() + '.webm', blob);   // {name, size, content_type, created_at, updated_at}
await pa.files.put('report.csv', 'a,b\n1,2', { type: 'text/csv' });      // string, Blob, File, ArrayBuffer or typed array
```

- The page can only write. It cannot read, list or delete stored files. Keep what the page must show again in memory or in `pa.data`.
- Same name overwrites, and every visitor can write. Use a unique name per file (time stamp or random part).
- Names: `[A-Za-z0-9._-]`, 1 to 128 characters, first character a letter or digit. No folders.
- Limits (defaults): 5 MB per file, 100 MB per page. Too large rejects with `.status === 413`, `.code === 'quota_exceeded'`. 60 writes per minute per visitor, and per page at most twice its page limit in upload bytes per hour (`429`, `.code === 'rate_limited'`: tell the visitor to try again later). At most 10000 files per page.
- The owner can raise or lower the limits per page: `pa files <slug> limit --file-mb 20 --page-mb 500` (`default` resets), `pa publish ... --file-mb 20 --page-mb 500`, or on the settings page.

You (the agent) and the owner get the files back:

```sh
pa files <slug> list --json                          # {files:[{name, size, content_type, created_at, updated_at}], count, bytes, max_file_mb, max_page_mb}
pa files <slug> get --all --out ./recordings --json  # {slug, files:[{name, path, size, content_type}]}; or: get <name>...
pa files <slug> put ./local.bin [--name n] --json
pa files <slug> rm <name> --json
pa files <slug> clear --json
```

`get` refuses to overwrite a local file without `--force`. The owner also sees the files behind the Files button on the page and on the settings page.

## Microphone: `pa.microphone`

The page's frame is locked, so `navigator.mediaDevices.getUserMedia` always fails in it. The app around the page records for the page instead.

No page switch is needed for the microphone. To store the recording the page needs `--allow files`:

```sh
pa publish ./recorder --allow files --json
```

```js
// Start from a click: browsers only ask for the microphone after a user action.
const rec = await pa.microphone.record({ maxSeconds: 120 });  // resolves when recording runs; default 600, max 3600
// rec.mimeType: e.g. "audio/webm;codecs=opus" (Safari: "audio/mp4")
const blob = await rec.stop();        // the audio as a Blob
await pa.files.put('note-' + Date.now() + (blob.type.includes('mp4') ? '.m4a' : '.webm'), blob);
```

- `rec.stop()` ends the recording and resolves with the Blob. `rec.cancel()` throws the audio away.
- `rec.done` resolves with the same Blob however the recording ended. The app shows the visitor a "Recording" pill with a Stop button, and `maxSeconds` also ends it, so use `rec.done.then(save)` when the page must always save.
- The visitor is asked: once per page by the app ("This page wants to use your microphone"; the owner is not asked) and the first time by the browser.
- Works on `/page/<slug>` and `/full/<slug>` (the links you share). Not on a bare `/embed/` link.
- One recording at a time. Moving to another file of the page cancels it.
- Rejections carry `.code`:

| `.code` | Meaning | What the page should say |
|---|---|---|
| `denied` | the visitor or browser refused, or there is no microphone | "allow the microphone and try again" |
| `no_app` | opened as a bare `/embed/` link, a local file, or embedded in another site | "open the page link" |
| `busy` | a recording already runs | |
| `not_supported` | the browser cannot record audio | |

Full example (record, then store):

```html
<button id="go">Record</button> <span id="status"></span>
<script>
(function () {
  var rec = null, out = document.getElementById('status'), go = document.getElementById('go');
  go.onclick = async function () {
    try {
      if (rec) { rec.stop(); return; }
      rec = await pa.microphone.record({ maxSeconds: 300 });
      go.textContent = 'Stop'; out.textContent = 'Recording';
      var blob = await rec.done;               // also ends on the app's Stop button or the time limit
      var f = await pa.files.put('note-' + Date.now() + '.webm', blob);
      out.textContent = 'Saved ' + f.name;
    } catch (e) {
      out.textContent = 'Error: ' + e.message;
    } finally {
      rec = null; go.textContent = 'Record';
    }
  };
})();
</script>
```

Then fetch the recordings with `pa files <slug> get --all --out <dir> --json`.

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
