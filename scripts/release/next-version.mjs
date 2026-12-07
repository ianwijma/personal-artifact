// Works out the next release version for the Release workflow (see README, "Releases").
//
//   node scripts/release/next-version.mjs <bump> <release-type>
//   git tag --list | node scripts/release/next-version.mjs <bump> <release-type> --stdin
//
//   bump:          patch | minor | major
//   release-type:  prerelease | release
//
// There is no version file: the version comes from the git tags only. Prints the next version
// without the "v" (the workflow adds it for the tag).
//
// - The base is the highest stable tag (`vX.Y.Z`). With none yet it is 0.0.0.
// - `release` bumps the base: 1.2.3 + minor → 1.3.0.
// - `prerelease` bumps the base the same way, then adds `-rc.N`: N is one more than the highest
//   existing `-rc.N` of that same target version, starting at 1 (1.2.3 + minor → 1.3.0-rc.1, then
//   1.3.0-rc.2, ...).
// - Tags that are not `vX.Y.Z` or `vX.Y.Z-rc.N` are ignored.
//
// The prerelease identifier is fixed to `rc`. No dependencies, so the workflow runs it as is.
// scripts/release/next-version.test.mjs covers the combinations.
import { execFileSync } from "node:child_process";
import { readFileSync } from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

export const BUMPS = ["patch", "minor", "major"];
export const RELEASE_TYPES = ["prerelease", "release"];
export const PRERELEASE_IDENTIFIER = "rc";

const NUMBER = "(0|[1-9]\\d*)";
const TAG = new RegExp(`^v${NUMBER}\\.${NUMBER}\\.${NUMBER}(?:-${PRERELEASE_IDENTIFIER}\\.([1-9]\\d*))?$`);

/** "v1.3.0-rc.2" → { major: 1, minor: 3, patch: 0, rc: 2 }; a stable tag has rc: null; else null. */
export function parseTag(tag) {
  const match = TAG.exec(tag);
  if (!match) return null;
  const [major, minor, patch] = match.slice(1, 4).map(Number);
  if (![major, minor, patch].every(Number.isSafeInteger)) return null;
  return { major, minor, patch, rc: match[4] === undefined ? null : Number(match[4]) };
}

function compareCore(a, b) {
  return a.major - b.major || a.minor - b.minor || a.patch - b.patch;
}

/** The next version (no "v") after the given tags, e.g. ["v1.2.3"] + minor + prerelease → "1.3.0-rc.1". */
export function nextVersion(tags, bump, releaseType) {
  if (!BUMPS.includes(bump)) {
    throw new Error(`Unknown version bump "${bump}". Use one of: ${BUMPS.join(", ")}.`);
  }
  if (!RELEASE_TYPES.includes(releaseType)) {
    throw new Error(
      `Unknown release type "${releaseType}". Use one of: ${RELEASE_TYPES.join(", ")}.`,
    );
  }
  const parsed = tags.map(parseTag).filter(Boolean);
  const stable = parsed.filter((tag) => tag.rc === null).sort(compareCore);
  const base = stable.at(-1) ?? { major: 0, minor: 0, patch: 0 };

  let { major, minor, patch } = base;
  if (bump === "major") [major, minor, patch] = [major + 1, 0, 0];
  else if (bump === "minor") [minor, patch] = [minor + 1, 0];
  else patch += 1;
  const target = `${major}.${minor}.${patch}`;
  if (releaseType === "release") return target;

  const sameTarget = parsed.filter(
    (tag) => tag.rc !== null && compareCore(tag, { major, minor, patch }) === 0,
  );
  const highest = Math.max(0, ...sameTarget.map((tag) => tag.rc));
  return `${target}-${PRERELEASE_IDENTIFIER}.${highest + 1}`;
}

// Run as a script (not when the tests import it).
if (process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  const args = process.argv.slice(2);
  const fromStdin = args.includes("--stdin");
  const [bump = "", releaseType = ""] = args.filter((arg) => arg !== "--stdin");
  try {
    const output = fromStdin
      ? readFileSync(0, "utf8")
      : execFileSync("git", ["tag", "--list", "v*"], { encoding: "utf8" });
    console.log(nextVersion(output.split(/\s+/).filter(Boolean), bump, releaseType));
  } catch (error) {
    console.error(error instanceof Error ? error.message : error);
    process.exit(1);
  }
}
