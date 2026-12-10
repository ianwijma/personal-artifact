<img src="assets/icon.svg" width="64" height="64" alt="">

# personal-artifact

A self-hosted alternative to Claude Artifacts for one owner. Publish HTML, Markdown or a folder with the `pa` CLI (or an agent skill) and get a private, versioned page URL. One Go binary, SQLite, files on disk or S3.

Created in [T3 Code](https://t3.codes).

## Install the CLI

- Download from GitHub releases (linux/darwin, amd64/arm64, checksums).
- Or: `go install github.com/ianwijma/personal-artifact/cmd/pa@<tag>`

## Run the image

```sh
docker run -d -p 8080:8080 -v pa-data:/data \
  -e PA_PUBLIC_URL=https://artifacts.example.com \
  -e PA_SECRET_KEY="$(head -c 32 /dev/urandom | base64)" \
  -e PA_OWNER_PASSWORD_HASH='<hash>' \
  ghcr.io/ianwijma/personal-artifacts:<tag>
```

The image appears on ghcr.io after the first release (see Releases). Until then build it locally with `make image` (tag `personal-artifacts:dev`).

The image runs as UID 65532. A fresh named volume mounted at `/data` gets that ownership automatically. A bind mount must be writable by UID 65532.
Use `-e PA_DEV=1` with an `http://` public URL for local tests only.

## Bootstrap

```sh
# 1. owner password hash (reads stdin)
printf '%s' 'my-password' | docker run --rm -i <image> admin hash-password

# 2. secret key (keep it; grants, link secrets and the proxy secrets depend on it:
#    if it changes, the stored proxy secrets are unreadable and must be set again)
head -c 32 /dev/urandom | base64

# 3. first CLI token (runs against the DB, same env as the server)
docker exec <container> /pa admin token create --label laptop     # k8s: kubectl exec

# 4. log in (token on stdin)
printf '%s' '<token>' | pa login --server https://artifacts.example.com
```

Then: `pa publish ./page.html` prints the URL `<host>/page/<id>` (framed view with an app bar; `/full/<id>` is full page, `/embed/<id>/` is bare content). The server gives the page ID; update it with `--id <id>`. Asset paths in pages must be relative (they resolve against `/embed/<id>/`). See `pa --help`.

## Helm

Chart: `deploy/helm/personal-artifacts`. Main values:

| Value | Meaning |
|---|---|
| `host` | public host; `PA_PUBLIC_URL` is `https://<host>` |
| `tls.secretName`, `tls.createCertificate`, `tls.issuerRef` | TLS secret, optional cert-manager Certificate |
| `existingSecret` | Secret with `PA_SECRET_KEY`, `PA_OWNER_PASSWORD_HASH` (+ S3 keys) |
| `persistence.*` | PVC for `/data` (RWO, 5Gi default) |
| `storage.url` | `file:///data/artifacts` or `s3://bucket?...` |
| `config` | extra non-secret `PA_*` settings |

```sh
helm install pa deploy/helm/personal-artifacts --set host=artifacts.example.com --set existingSecret=pa-secrets
```

Traefik has no upload body limit by default; nginx needs `proxy-body-size`.

## DNS and certificate

One host (for example `artifacts.example.com`), one A/CNAME record. No wildcard DNS or wildcard certificate. cert-manager is optional: set `tls.createCertificate=true`, or bring your own TLS secret.

## Backup and restore

- SQLite is the only state besides the blobs. The sweeper writes a `VACUUM INTO` copy to the blob store under `backups/` every `PA_BACKUP_INTERVAL` (default 6h, `0` disables) and keeps the newest `PA_BACKUP_KEEP` (default 14).
- With the default storage, backups are in `/data/artifacts/backups/` (on the same volume, so also copy them off the volume).
- There is no restore command. To restore: stop the server, copy a backup file over `PA_DB_PATH` (default `/data/meta.sqlite`), start the server.

## Releases

One manually started workflow, `.github/workflows/release.yml` ("Release"). Start it from the Actions tab (Run workflow, on `main`) or:

```sh
gh workflow run release.yml -f version_bump=patch -f release_type=prerelease -f dry_run=true
```

| Input | Values (default first) |
|---|---|
| `version_bump` | `patch`, `minor`, `major` |
| `release_type` | `prerelease` (release candidate), `release` (stable) |
| `dry_run` | `true`, `false` |

- **Version naming:** no version file, the git tags are the version. The base is the latest stable tag (`v0.0.0` when none). `release` bumps it (`v1.2.3` + minor = `v1.3.0`). `prerelease` bumps it and adds `-rc.N`, one more than the highest rc of that version (`v1.3.0-rc.1`, then `v1.3.0-rc.2`). Prereleases are marked as such on GitHub and the image gets no `latest` tag.
- **Dry run (the default):** works out the version and blockers (plan summary), runs the checks (gofmt, vet, tests, goreleaser config, Helm chart, image build), builds the image (linux/amd64, not pushed) and builds the CLI archives with a goreleaser snapshot. It stops before the tag: nothing is tagged, pushed or released.
- **Real run (`dry_run=false`):** after the checks, pushes the tag, then goreleaser publishes the archives, checksums and GitHub Release (generated notes; a stable release lists changes since the previous stable tag, not the last rc), and the image goes to `ghcr.io/ianwijma/personal-artifacts:<version>` (linux/amd64, linux/arm64; also `latest` for stable). `pa version` shows the version and commit.
- **Deployment:** a stable real run then deploys itself: the `deploy` job sets `newTag` in `kubernetes/apps/artifact/kustomization.yaml` on `develop` of [ianwijma/homelab](https://github.com/ianwijma/homelab), and Argo CD rolls it out to https://artifact.wijma.cloud within a few minutes. Prereleases and dry runs never deploy. It pushes with a write deploy key on the homelab repository (secret `HOMELAB_DEPLOY_KEY` in the `production` environment). Roll back by reverting the deploy commit in the homelab.
- **Blockers:** not run from `main`, `main` moved since the run started, tag or GitHub Release already exists, working tree not clean.
- If a publish job fails, use "Re-run failed jobs": it builds the tag already pushed.
- Test the version script locally: `node --test scripts/release/next-version.test.mjs`.

## Page sandbox and sources

| Env | Default | Effect |
|---|---|---|
| `PA_PAGE_SANDBOX` | `true` | locked frame: page JS cannot reach cookies or the API. `false` only for pages you trust |
| `PA_PAGE_SOURCES` | `claude` | scripts/styles/fonts limited to known CDNs and Google Fonts; images, media, fetch open (https). `open` removes the limit |
| `PA_PAGE_SOURCES_EXTRA` | empty | space-separated extra origins for scripts, styles, fonts |

The locked frame sends no cookies on a page's own CSS, JS and image requests, so private, link and password pages are served under `/embed/~<token>/<id>/...` (a short-lived page token in the path; the server redirects there and hides the token in logs). Public pages and the URLs you copy stay clean.

All settings: `docs/spec.md` section 11.

## Agent skill

`skills/personal-artifacts/` is a skill for coding agents (add it as a Skillshare source). It only triggers when you ask to publish to your own server.

## Development

Go runs in Docker only (no local Go needed).

| Command | Does |
|---|---|
| `make test [PKG=./internal/cli/...]` | unit tests |
| `make lint` | gofmt check and vet |
| `make build` | `bin/pa` |
| `make image` / `make image-size` | build `personal-artifacts:dev`, size check |
| `make helm-check` | helm lint, template, kubeconform |
| `scripts/e2e.sh` | builds image and CLI, runs the whole flow against a container (`PORT` default 18080) |

Image size is about 53 MB, above the 30 MB target. `make image-size` temporarily fails only above 60 MB (open question Q3 in `docs/open-questions.md`).

Docs: `docs/spec.md` (spec), `docs/decisions.md`, `docs/open-questions.md`.
