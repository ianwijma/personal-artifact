#!/usr/bin/env bash
# End-to-end test: runs the image with PA_DEV=1 and drives it with bin/pa.
# Needs docker, curl, jq. Usage: scripts/e2e.sh   (PORT=18080 by default)
set -euo pipefail

cd "$(dirname "$0")/.."

PORT="${PORT:-18080}"
IMAGE="${IMAGE:-personal-artifacts:dev}"
NAME="pa-e2e-$$"
BASE="http://localhost:$PORT"
WORK="$(mktemp -d)"
FAILS=0

cleanup() {
  docker rm -f "$NAME" >/dev/null 2>&1 || true
  docker volume rm "$NAME-data" >/dev/null 2>&1 || true
  rm -rf "$WORK"
}
trap cleanup EXIT

ok()   { echo "PASS  $1"; }
bad()  { echo "FAIL  $1"; FAILS=$((FAILS + 1)); }
check() { # check <name> <command...>: pass when the command succeeds
  local name="$1"; shift
  if "$@" >/dev/null 2>&1; then ok "$name"; else bad "$name"; fi
}

# pa runs the CLI against the test server with an isolated config dir.
pa() {
  XDG_CONFIG_HOME="$WORK/cfg" PA_SERVER="$BASE" PA_TOKEN="$TOKEN" bin/pa "$@"
}
status() { curl -s -o /dev/null -w '%{http_code}' "$@"; }
body_has() { # body_has <needle> <curl args...>
  local needle="$1"; shift
  curl -s "$@" | grep -- "$needle" >/dev/null
}

echo "== build"
make image >/dev/null 2>&1
make build >/dev/null 2>&1

echo "== start container on port $PORT"
SECRET_KEY="$(head -c 32 /dev/urandom | base64)"
HASH="$(printf 'e2e-owner-pw' | docker run --rm -i "$IMAGE" admin hash-password)"
docker run -d --name "$NAME" -p "$PORT:8080" \
  -v "$NAME-data:/data" \
  -e PA_DEV=1 -e PA_PUBLIC_URL="$BASE" \
  -e PA_SECRET_KEY="$SECRET_KEY" -e PA_OWNER_PASSWORD_HASH="$HASH" \
  "$IMAGE" >/dev/null

for _ in $(seq 1 60); do
  [ "$(status "$BASE/healthz" || true)" = "200" ] && break
  sleep 0.5
done
if [ "$(status "$BASE/healthz" || true)" != "200" ]; then
  echo "FAIL  healthz"; docker logs "$NAME" 2>&1 | tail -20; exit 1
fi
ok "healthz"

TOKEN="$(docker exec "$NAME" /pa admin token create --label e2e | tail -n1)"
[ -n "$TOKEN" ] || { echo "FAIL  token create"; exit 1; }
ok "token create"

echo "== fixtures"
mkdir -p "$WORK/src/site"
printf '<!doctype html><html><head><title>Hello HTML</title></head><body><p>html-marker-1</p></body></html>\n' > "$WORK/src/hello.html"
printf '# Hello MD\n\nmd-marker-2\n' > "$WORK/src/notes.md"
printf '<!doctype html><html><head><title>Site</title><link rel="stylesheet" href="app.css"></head><body><p>site-marker-3</p></body></html>\n' > "$WORK/src/site/index.html"
printf 'body { color: #123456; }\n' > "$WORK/src/site/app.css"

echo "== cli"
J="$(pa whoami --json)"
check "whoami" test "$(jq -r .token_label <<<"$J")" = "e2e"

# The server gives the page ID; keep it and pass --id to update.
J="$(pa publish "$WORK/src/hello.html" --tag e2e --json)"
ID_HTML="$(jq -r .slug <<<"$J")"
check "publish html" test "$(jq -r .url <<<"$J")" = "$BASE/page/$ID_HTML"
check "publish html created" test "$(jq -r .created <<<"$J")" = "true"

J="$(pa publish "$WORK/src/notes.md" --json)"
ID_MD="$(jq -r .slug <<<"$J")"
check "publish markdown" test "$(jq -r .url <<<"$J")" = "$BASE/page/$ID_MD"

J="$(pa publish "$WORK/src/site" --json)"
ID_SITE="$(jq -r .slug <<<"$J")"
check "publish folder" test "$(jq -r .url <<<"$J")" = "$BASE/page/$ID_SITE"

J="$(pa publish "$WORK/src/hello.html" --id "$ID_HTML" --tag e2e --json)"
check "re-publish idempotent (created:false)" test "$(jq -r .created <<<"$J")" = "false"
J="$(pa publish "$WORK/src/hello.html" --id "$ID_HTML" --tag e2e --expire 7d --json)"
check "meta-only change: no new version" test "$(jq -r '"\(.created) \(.version)"' <<<"$J")" = "false 1"
check "publish: --slug is a usage error (exit 2)" bash -c "XDG_CONFIG_HOME='$WORK/cfg' PA_SERVER='$BASE' PA_TOKEN='$TOKEN' bin/pa publish '$WORK/src/hello.html' --slug x >/dev/null 2>&1; test \$? -eq 2"

check "list contains $ID_HTML" bash -c "XDG_CONFIG_HOME='$WORK/cfg' PA_SERVER='$BASE' PA_TOKEN='$TOKEN' bin/pa list --json | jq -e '.pages[] | select(.slug==\"$ID_HTML\")'"

echo "== viewing"
CODE="$(status "$BASE/embed/$ID_HTML/")"
LOC="$(curl -s -o /dev/null -w '%{redirect_url}' "$BASE/embed/$ID_HTML/")"
if [ "$CODE" = "302" ] && [[ "$LOC" == *"/login"* ]]; then ok "private page redirects to /login"; else bad "private page redirects to /login (got $CODE $LOC)"; fi

J="$(pa share $ID_HTML --link --json)"
SECRET_URL="$(jq -r .secret_url <<<"$J")"
JAR="$WORK/jar"
CODE="$(status -c "$JAR" -b "$JAR" "$SECRET_URL")"
check "secret link answers 302" test "$CODE" = "302"
CODE="$(status -c "$JAR" -b "$JAR" "$BASE/embed/$ID_HTML/")"
check "link grant: HTML redirects to tokenized path" test "$CODE" = "302"
TLOC="$(curl -s -o /dev/null -b "$JAR" -w '%{redirect_url}' "$BASE/embed/$ID_HTML/")"
check "link grant: page content (tokenized, no cookie)" body_has "html-marker-1" "$TLOC"

pa share $ID_MD --public --json >/dev/null
check "public md: 200 unauth" test "$(status "$BASE/embed/$ID_MD/")" = "200"
check "public md: rendered HTML" body_has "<h1" "$BASE/embed/$ID_MD/"
check "public md: content" body_has "md-marker-2" "$BASE/embed/$ID_MD/"

pa share $ID_SITE --public --json >/dev/null
check "public folder: index 200" test "$(status "$BASE/embed/$ID_SITE/")" = "200"
check "public folder: asset 200" test "$(status "$BASE/embed/$ID_SITE/app.css")" = "200"
check "public folder: asset content" body_has "123456" "$BASE/embed/$ID_SITE/app.css"

printf 'e2e-page-pw' | pa share $ID_HTML --password-stdin --json >/dev/null
check "password page: unauth not 200" test "$(status "$BASE/embed/$ID_HTML/")" != "200"
PJAR="$WORK/pjar"
CODE="$(status -c "$PJAR" -b "$PJAR" --data-urlencode "password=e2e-page-pw" "$BASE/_pa/login/$ID_HTML")"
check "password login 302" test "$CODE" = "302"
check "password grant: HTML redirects to tokenized path" test "$(status -b "$PJAR" "$BASE/embed/$ID_HTML/")" = "302"
TLOC="$(curl -s -o /dev/null -b "$PJAR" -w '%{redirect_url}' "$BASE/embed/$ID_HTML/")"
check "password grant: content (tokenized, no cookie)" body_has "html-marker-1" "$TLOC"

echo "== trash"
pa rm $ID_MD --json >/dev/null
CODE="$(status "$BASE/embed/$ID_MD/")"
check "rm: page not served (got $CODE)" test "$CODE" != "200"
check "list --trash contains $ID_MD" bash -c "XDG_CONFIG_HOME='$WORK/cfg' PA_SERVER='$BASE' PA_TOKEN='$TOKEN' bin/pa list --trash --json | jq -e '.pages[] | select(.slug==\"$ID_MD\")'"
pa restore $ID_MD --json >/dev/null
check "restore: served again" test "$(status "$BASE/embed/$ID_MD/")" = "200"

echo "== gallery"
GJAR="$WORK/gjar"
check "gallery: / redirects to login without session" test "$(status "$BASE/")" = "302"
check "gallery: login page 200" test "$(status "$BASE/login")" = "200"
check "gallery: wrong password rejected" test "$(status --data-urlencode "password=nope" "$BASE/login")" = "401"
CODE="$(status -c "$GJAR" --data-urlencode "password=e2e-owner-pw" "$BASE/login")"
check "gallery: login 303" test "$CODE" = "303"
pa share $ID_SITE --private --json >/dev/null
TLOC="$(curl -s -o /dev/null -b "$GJAR" -w '%{redirect_url}' "$BASE/embed/$ID_SITE/")"
check "private site: clean HTML redirects to /embed/~token/" bash -c '[[ "$1" == "$2/embed/~"* ]]' _ "$TLOC" "$BASE"
check "private site: CSS via tokenized path, no cookie" body_has "123456" "${TLOC}app.css"
check "private site: CSS on clean path without cookie is not served" test "$(status "$BASE/embed/$ID_SITE/app.css")" = "302"
pa share $ID_SITE --public --json >/dev/null
check "gallery: list 200" test "$(status -b "$GJAR" "$BASE/")" = "200"
check "gallery: list shows slug" body_has "$ID_HTML" -b "$GJAR" "$BASE/"
check "gallery: list shows title" body_has "Hello HTML" -b "$GJAR" "$BASE/"
check "gallery: q filter finds page" body_has "<code>$ID_SITE</code>" -b "$GJAR" "$BASE/?q=$ID_SITE"
check "gallery: q filter hides other page" bash -c '! curl -s -b "$1" "$2" | grep -- "<code>$3</code>" >/dev/null' _ "$GJAR" "$BASE/?q=$ID_SITE" "$ID_HTML"
check "gallery: details 200" test "$(status -b "$GJAR" "$BASE/details/$ID_HTML")" = "200"
check "gallery: trash 200" test "$(status -b "$GJAR" "$BASE/trash")" = "200"
check "gallery: tokens lists e2e" body_has "e2e" -b "$GJAR" "$BASE/tokens"
check "gallery: static app.js" test "$(status "$BASE/static/app.js")" = "200"

echo "== pull"
pa pull $ID_SITE --out "$WORK/pulled" --json >/dev/null
check "pull: index.html" test -f "$WORK/pulled/index.html"
check "pull: app.css" test -f "$WORK/pulled/app.css"

echo "== runtime (M4)"
check "runtime: script tag injected into HTML" body_has "data-pa-page=\"$ID_SITE\"" "$BASE/embed/$ID_SITE/"
check "runtime: tag injected once" test "$(curl -s "$BASE/embed/$ID_SITE/" | grep -o '/_pa/assets/runtime-' | wc -l)" = "1"
check "runtime: CSS not modified" bash -c '! curl -s "$1" | grep "data-pa-page" >/dev/null' _ "$BASE/embed/$ID_SITE/app.css"
check "runtime: JS asset 200" test "$(status "$BASE/_pa/assets/runtime-11.js")" = "200"
check "runtime: JS asset has window.pa" body_has "window.pa" "$BASE/_pa/assets/runtime-11.js"
J="$(pa share $ID_SITE --link --expire 7d --json)"
check "share expire: share_expires_at set" test "$(jq -r '.share_expires_at // empty' <<<"$J")" != ""

echo "== comments (M5)"
printf 'e2e note' | pa comments add $ID_SITE --body-stdin --json >/dev/null
check "comments: add then list shows it" bash -c "XDG_CONFIG_HOME='$WORK/cfg' PA_SERVER='$BASE' PA_TOKEN='$TOKEN' bin/pa comments $ID_SITE --json | jq -e '.comments[] | select(.body==\"e2e note\" and .author_kind==\"agent\")'"
check "comments: review redirects to the framed page" test "$(status -b "$GJAR" "$BASE/review/$ID_SITE")" = "302"
check "framed shell 200 with session" test "$(status -b "$GJAR" "$BASE/page/$ID_SITE")" = "200"
pa share $ID_SITE --public --comments on --json >/dev/null
PAGE_HTML="$(curl -s "$BASE/embed/$ID_SITE/")"
PTOKEN="$(printf '%s' "$PAGE_HTML" | grep -o 'data-pa-token="[^"]*"' | cut -d'"' -f2 | sed -n 1p || true)"
check "comments: viewer can post with the page token (setting on)" test "$(status -X POST -H "Authorization: PA-Page $PTOKEN" -H 'Content-Type: application/json' -d '{"name":"Ann","body":"from a viewer"}' "$BASE/_pa/comments/$ID_SITE")" = "201"
# Counts are flushed every 60 s: wait for the first flush.
TOTAL=0
for _ in $(seq 1 75); do
  TOTAL="$(pa stats $ID_SITE --json | jq -r .total)"
  [ "$TOTAL" -ge 1 ] 2>/dev/null && break
  sleep 1
done
check "stats: pa stats returns a count (got $TOTAL)" test "$TOTAL" -ge 1

echo "== compare and print (M6)"
printf '<!doctype html><html><head><title>Site</title></head><body><p>site-marker-3 plus fresh-words</p></body></html>\n' > "$WORK/src/site/index.html"
pa publish "$WORK/src/site" --id $ID_SITE --json >/dev/null
J="$(pa compare $ID_SITE 1 2 --json)"
check "compare: added_words > 0" test "$(jq -r .added_words <<<"$J")" -gt 0
check "compare: view has pa-add marks" body_has 'pa-add' -b "$GJAR" "$BASE/embed/$ID_SITE@1~2/"
check "print: view references the print asset" body_has '/_pa/assets/print-' "$BASE/embed/$ID_SITE/?_pa=print"

echo "== page services (M7)"
printf '{"n":1}' | pa data $ID_SITE set k1 --value-stdin --json >/dev/null
J="$(pa data $ID_SITE get k1 --json)"
check "data: set then get round trip" test "$(jq -r .value.n <<<"$J")" = "1"
check "data: runtime has pa.data" body_has "pa.data" "$BASE/_pa/assets/runtime-11.js"
printf 'e2e-secret-value' | pa secret set e2e-key --upstream https://example.com --header "Authorization: Bearer {{value}}" --value-stdin --json >/dev/null
J="$(pa secret list --json)"
check "secret: list has the name" jq -e '.secrets[] | select(.name=="e2e-key")' <<<"$J"
check "secret: list has no value" bash -c '! grep -q e2e-secret-value <<<"$1"' _ "$J"
check "secret: gallery /secrets 200 with session" test "$(status -b "$GJAR" "$BASE/secrets")" = "200"

echo
if [ "$FAILS" -eq 0 ]; then
  echo "E2E OK"
else
  echo "E2E FAILED: $FAILS step(s)"
  docker logs "$NAME" 2>&1 | tail -20
  exit 1
fi
