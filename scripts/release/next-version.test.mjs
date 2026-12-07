// Run: node --test scripts/release/
import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { test } from "node:test";
import { fileURLToPath } from "node:url";
import { nextVersion, parseTag } from "./next-version.mjs";

const cases = [
  // [tags, bump, type, expected]
  [[], "patch", "release", "0.0.1"],
  [[], "minor", "release", "0.1.0"],
  [[], "major", "release", "1.0.0"],
  [[], "patch", "prerelease", "0.0.1-rc.1"],
  [[], "minor", "prerelease", "0.1.0-rc.1"],
  [["v1.2.3"], "patch", "release", "1.2.4"],
  [["v1.2.3"], "minor", "release", "1.3.0"],
  [["v1.2.3"], "major", "release", "2.0.0"],
  [["v1.2.3"], "minor", "prerelease", "1.3.0-rc.1"],
  // The base is the highest stable tag, not the last one listed or the string order.
  [["v1.9.0", "v1.10.0", "v1.2.0"], "patch", "release", "1.10.1"],
  // The next rc of the same target.
  [["v1.2.3", "v1.3.0-rc.1"], "minor", "prerelease", "1.3.0-rc.2"],
  [["v1.2.3", "v1.3.0-rc.1", "v1.3.0-rc.9", "v1.3.0-rc.10"], "minor", "prerelease", "1.3.0-rc.11"],
  // An rc of another target does not count.
  [["v1.2.3", "v1.3.0-rc.4"], "patch", "prerelease", "1.2.4-rc.1"],
  [["v1.2.3", "v1.3.0-rc.4"], "major", "prerelease", "2.0.0-rc.1"],
  // Releasing after candidates gives the stable version.
  [["v1.2.3", "v1.3.0-rc.2"], "minor", "release", "1.3.0"],
  // After the stable release the rc counter starts again for the next target.
  [["v1.2.3", "v1.3.0-rc.2", "v1.3.0"], "minor", "prerelease", "1.4.0-rc.1"],
  // Other tags are ignored.
  [["latest", "v1", "v1.2", "v1.2.3-beta.1", "v1.2.3-rc.0", "v1.2.3-rc.01", "v01.2.3", "x1.2.3"], "patch", "release", "0.0.1"],
];

for (const [tags, bump, type, expected] of cases) {
  test(`${JSON.stringify(tags)} + ${bump} ${type} → ${expected}`, () => {
    assert.equal(nextVersion(tags, bump, type), expected);
  });
}

test("parseTag", () => {
  assert.deepEqual(parseTag("v1.3.0-rc.2"), { major: 1, minor: 3, patch: 0, rc: 2 });
  assert.deepEqual(parseTag("v1.3.0"), { major: 1, minor: 3, patch: 0, rc: null });
  assert.equal(parseTag("1.3.0"), null);
});

test("rejects a wrong bump or release type", () => {
  assert.throws(() => nextVersion([], "huge", "release"), /Unknown version bump/);
  assert.throws(() => nextVersion([], "patch", "beta"), /Unknown release type/);
});

test("the script reads tags from stdin", () => {
  const script = fileURLToPath(new URL("./next-version.mjs", import.meta.url));
  const out = execFileSync("node", [script, "minor", "prerelease", "--stdin"], {
    input: "v1.2.3\nv1.3.0-rc.1\n",
    encoding: "utf8",
  });
  assert.equal(out.trim(), "1.3.0-rc.2");
});
