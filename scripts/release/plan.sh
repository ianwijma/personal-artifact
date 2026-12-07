#!/usr/bin/env bash
# Release workflow, `plan` job: checks for blockers and writes the release plan to the job
# summary. Exits non-zero (after writing the summary) on a blocker, so nothing is pushed or
# released.
#
# Environment:
#   VERSION, TAG, PRERELEASE     from scripts/release/next-version.mjs (PRERELEASE: true|false)
#   BUMP, RELEASE_TYPE, DRY_RUN  the workflow inputs
#   IMAGE                        the image repository, e.g. ghcr.io/ianwijma/personal-artifacts
#   DEFAULT_BRANCH               the repository's default branch
#   GH_TOKEN                     for the gh CLI (the token needs contents: read)
#   GITHUB_STEP_SUMMARY, GITHUB_REF_NAME, GITHUB_REPOSITORY, GITHUB_OUTPUT  set by GitHub Actions
# Output: previous_stable (newest stable tag, when there is one).
set -euo pipefail

: "${VERSION:?}" "${TAG:?}" "${PRERELEASE:?}" "${BUMP:?}" "${RELEASE_TYPE:?}" "${DRY_RUN:?}"
: "${IMAGE:?}" "${DEFAULT_BRANCH:?}"
summary="${GITHUB_STEP_SUMMARY:-/dev/stdout}"
cd "$(dirname "$0")/../.."

# The lookups below tell "not there" apart from a failed query (network, auth, API errors): a
# failed query stops the plan, so it never reports a blocker as absent.

# Prints the tag of a release, or "none" when there is no such release.
# Without arguments: the release marked latest (never a prerelease or draft).
release_tag() {
  local out
  if out="$(gh release view "$@" --json tagName --jq .tagName 2>&1)"; then
    echo "$out"
  elif [[ "$out" == *"release not found"* ]]; then
    echo none
  else
    echo "::error::Could not look up GitHub Releases: ${out}" >&2
    return 1
  fi
}

gh_latest="$(release_tag)"
gh_newest="$(gh release list --limit 1 --json tagName --jq '.[0].tagName // "none"')"
# The newest stable tag, as next-version.mjs sees it. "none" when no `v*` tag exists yet.
last_stable="$(git tag --list 'v*' --sort=-v:refname | grep -E '^v[0-9]+\.[0-9]+\.[0-9]+$' | head -n 1 || true)"
last_stable="${last_stable:-none}"
last_tag="$(git describe --tags --abbrev=0 --match 'v*' 2>/dev/null || echo none)"
gh_release="$(release_tag "$TAG")"

# The repository is private and the checkout keeps no git credentials, so the remote lookups use
# the API. 404 = the tag does not exist; any other failure stops the plan.
tag_status=2
if out="$(gh api "repos/${GITHUB_REPOSITORY:?}/git/ref/tags/${TAG}" --jq .ref 2>&1)"; then
  tag_status=0
elif [[ "$out" != *"HTTP 404"* ]]; then
  echo "::error::Could not check the remote for the tag ${TAG}: ${out}"
  exit 1
fi

# The tip of the default branch on the remote.
remote_head="$(gh api "repos/${GITHUB_REPOSITORY}/git/ref/heads/${DEFAULT_BRANCH}" --jq .object.sha)"
head_sha="$(git rev-parse HEAD)"

# Each check is a blocker: the run stops here and nothing is pushed or released.
blockers=()
if [[ "${GITHUB_REF_NAME:-$DEFAULT_BRANCH}" != "$DEFAULT_BRANCH" ]]; then
  blockers+=("Releases run from \`${DEFAULT_BRANCH}\` only (got \`${GITHUB_REF_NAME}\`).")
fi
if [[ "$remote_head" != "$head_sha" ]]; then
  blockers+=("This run is at \`${head_sha:0:7}\`, but \`${DEFAULT_BRANCH}\` is at \`${remote_head:0:7}\`. Start the release again.")
fi
if [[ -n "$(git status --porcelain)" ]]; then
  blockers+=("The working tree is not clean.")
fi
if (( tag_status == 0 )); then
  blockers+=("The tag \`${TAG}\` already exists.")
fi
if [[ "$gh_release" != none ]]; then
  blockers+=("A GitHub Release for \`${TAG}\` already exists.")
fi

if [[ "$PRERELEASE" == "true" ]]; then
  latest_after="\`${gh_latest}\` (\`${TAG}\` as a prerelease)"
  image_tags="\`${IMAGE}:${VERSION}\`"
else
  latest_after="\`${TAG}\`"
  image_tags="\`${IMAGE}:${VERSION}\` and \`${IMAGE}:latest\`"
fi
if [[ -n "${GITHUB_OUTPUT:-}" && "$last_stable" != none ]]; then
  echo "previous_stable=${last_stable}" >> "$GITHUB_OUTPUT"
fi
if [[ "$last_tag" == none ]]; then range=HEAD; else range="${last_tag}..HEAD"; fi

{
  echo "## Release plan: \`${last_stable}\` → \`${TAG}\`"
  if [[ "$DRY_RUN" == "true" ]]; then
    echo "> **Dry run:** nothing will be tagged, pushed or released. The checks, the image build (not pushed) and a goreleaser snapshot run."
  fi
  echo
  echo "| | Now | After this release |"
  echo "|---|---|---|"
  echo "| Latest stable tag | \`${last_stable}\` | $([[ "$PRERELEASE" == "true" ]] && echo "\`${last_stable}\`" || echo "\`${TAG}\`") |"
  echo "| Latest GitHub Release | \`${gh_latest}\` | ${latest_after} |"
  echo "| Newest GitHub Release (incl. prereleases) | \`${gh_newest}\` | \`${TAG}\` |"
  echo "| Newest git tag | \`${last_tag}\` | \`${TAG}\` |"
  echo
  echo "- **Version bump:** \`${BUMP}\`, **release type:** \`${RELEASE_TYPE}\`"
  echo "- **Commit:** \`${head_sha:0:7}\` on \`${GITHUB_REF_NAME:-HEAD}\`"
  echo "- **Binaries:** a GitHub Release \`${TAG}\` with the CLI archives and checksums$([[ "$PRERELEASE" == "true" ]] && echo ", marked as a prerelease")"
  echo "- **Images pushed by the release:** ${image_tags} (linux/amd64, linux/arm64)"
  echo
  echo "### Blockers"
  if (( ${#blockers[@]} )); then
    for b in "${blockers[@]}"; do echo "- ❌ ${b}"; done
  else
    echo "- ✅ None. The run continues by itself once the checks are green. Cancel the run to stop it."
  fi
  echo
  echo "### Changes since \`${last_tag}\`"
  git log --no-merges -n 50 --format='- %s (`%h`)' "$range"
} >> "$summary"

for b in "${blockers[@]}"; do echo "::error::${b//\`/}"; done
(( ${#blockers[@]} == 0 ))
