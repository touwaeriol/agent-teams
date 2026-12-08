import assert from "node:assert/strict";
import { cpSync, mkdirSync, mkdtempSync, readFileSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { test } from "node:test";
import { fileURLToPath } from "node:url";
import { PLACES, mismatches, setVersion } from "./version.mjs";

const repo = fileURLToPath(new URL("..", import.meta.url));

/** A copy of VERSION and every derived place, so the tests never touch the checkout. */
function fixture() {
  const root = mkdtempSync(join(tmpdir(), "version-"));
  for (const file of ["VERSION", ...PLACES.map((p) => p.file)]) {
    mkdirSync(dirname(join(root, file)), { recursive: true });
    cpSync(join(repo, file), join(root, file));
  }
  return root;
}
const edit = (root, file, fn) => writeFileSync(join(root, file), fn(readFileSync(join(root, file), "utf8")));

test("the repository agrees with VERSION", () => {
  assert.deepEqual(mismatches(repo), []);
});

test("set rewrites VERSION and every place, keeping the rest of each file", () => {
  const root = fixture();
  setVersion(root, "3.4.5-rc.1");
  assert.equal(readFileSync(join(root, "VERSION"), "utf8"), "3.4.5-rc.1\n");
  assert.deepEqual(mismatches(root), []);
  const lock = JSON.parse(readFileSync(join(root, "node/package-lock.json"), "utf8"));
  assert.equal(lock.packages[""].version, "3.4.5-rc.1");
  assert.equal(lock.packages[""].name, "@agent-teams/node");
  assert.match(readFileSync(join(root, "mobile/capacitor.config.json"), "utf8"), /"AgentTeamsApp\/3\.4\.5-rc\.1"/);
  assert.match(readFileSync(join(root, "node/src/version.ts"), "utf8"), /DAEMON_VERSION = "3\.4\.5-rc\.1";\n.*CLAUDE_SDK_VERSION/s);
});

test("set is a no-op on files already at the version", () => {
  const root = fixture();
  const before = PLACES.map((p) => readFileSync(join(root, p.file), "utf8"));
  setVersion(root, readFileSync(join(root, "VERSION"), "utf8").trim());
  assert.deepEqual(PLACES.map((p) => readFileSync(join(root, p.file), "utf8")), before);
});

test("check names each place that drifted", () => {
  const root = fixture();
  edit(root, "web/package.json", (t) => t.replace(/"version": "[^"]*"/, '"version": "9.9.9"'));
  edit(root, "desktop/package-lock.json", (t) => { const l = JSON.parse(t); l.packages[""].version = "0.0.1"; return JSON.stringify(l); });
  edit(root, "node/src/version.ts", (t) => t.replace(/DAEMON_VERSION = "[^"]*"/, 'DAEMON_VERSION = "1.0.0"'));
  const v = readFileSync(join(root, "VERSION"), "utf8").trim();
  assert.deepEqual(mismatches(root), [
    { file: "web/package.json", found: "9.9.9" },
    { file: "desktop/package-lock.json", found: `${v} / 0.0.1` },
    { file: "node/src/version.ts", found: "1.0.0" },
  ]);
});

test("set refuses something that is not a version", () => {
  assert.throws(() => setVersion(fixture(), "v2.1"), /not a version/);
});
