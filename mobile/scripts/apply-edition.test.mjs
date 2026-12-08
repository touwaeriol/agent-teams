import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { cpSync, mkdtempSync, readFileSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test } from "node:test";
import { pathToFileURL } from "node:url";
import { applyEdition, withBundleId, withPlistDisplayName, withStringsDisplayName } from "./apply-edition.mjs";
import { EDITIONS, edition } from "./edition.mjs";

const CN_NAME = "Agent Teams - 智能体团队";

const ios = new URL("../ios/App/", import.meta.url);

test("editions.json: every edition has a distinct Bundle ID, display name and profile; global is today's app", () => {
  assert.deepEqual(edition("global"), { name: "global", appId: "ai.prophey.agentteams", displayName: "Agent Teams", iosProfile: "Agent Teams App Store", privacyPage: "privacy.html" });
  assert.deepEqual(edition("cn"), { name: "cn", appId: "ai.prophey.agentteams.cn", displayName: CN_NAME, iosProfile: "AgentTeams CN App Store", privacyPage: "privacy-cn.html" });
  for (const field of ["appId", "iosProfile"]) {
    const values = Object.values(EDITIONS).map((e) => e[field]);
    assert.equal(new Set(values).size, values.length, field);
  }
  assert.throws(() => edition("eu"), /unknown edition "eu"/);
});

test("the edition defaults to AGENT_TEAMS_EDITION, then global", () => {
  const saved = process.env.AGENT_TEAMS_EDITION;
  try {
    delete process.env.AGENT_TEAMS_EDITION;
    assert.equal(edition().name, "global");
    process.env.AGENT_TEAMS_EDITION = "cn";
    assert.equal(edition().name, "cn");
  } finally {
    if (saved === undefined) delete process.env.AGENT_TEAMS_EDITION;
    else process.env.AGENT_TEAMS_EDITION = saved;
  }
});

test("withBundleId swaps every App target Bundle ID and refuses a project without it", () => {
  const pbx = "A = 1;\n\t\tPRODUCT_BUNDLE_IDENTIFIER = ai.prophey.agentteams;\n\t\tPRODUCT_BUNDLE_IDENTIFIER = ai.prophey.agentteams;\n";
  assert.equal(withBundleId(pbx, "ai.prophey.agentteams.cn"), pbx.replaceAll("agentteams;", "agentteams.cn;"));
  assert.throws(() => withBundleId("A = 1;", "x"));
});

test("display name helpers replace or add CFBundleDisplayName", () => {
  const plist = "<key>CFBundleDisplayName</key>\n        <string>Agent Teams</string>";
  assert.equal(withPlistDisplayName(plist, CN_NAME), `<key>CFBundleDisplayName</key>\n        <string>${CN_NAME}</string>`);
  assert.equal(withPlistDisplayName(plist, "A & <B> $1 $&"), "<key>CFBundleDisplayName</key>\n        <string>A &amp; &lt;B&gt; $1 $&amp;</string>");
  assert.throws(() => withPlistDisplayName("<dict/>", CN_NAME));
  const strings = '"NSMicrophoneUsageDescription" = "x";\n';
  const added = withStringsDisplayName(strings, CN_NAME);
  assert.equal(added, `"NSMicrophoneUsageDescription" = "x";\n"CFBundleDisplayName" = "${CN_NAME}";\n`);
  assert.equal(withStringsDisplayName(added, CN_NAME), added);
  assert.equal(withStringsDisplayName('"CFBundleDisplayName" = "Old";\n', "New"), '"CFBundleDisplayName" = "New";\n');
  assert.equal(withStringsDisplayName('"CFBundleDisplayName" = "Old";\n', 'Say "hi" \\ $1 $&'), '"CFBundleDisplayName" = "Say \\"hi\\" \\\\ $1 $&";\n');
});

test("applyEdition rewrites a copy of the iOS project for cn and leaves global alone", () => {
  const dir = mkdtempSync(join(tmpdir(), "agent-teams-ios-"));
  try {
    cpSync(ios, dir, { recursive: true, filter: (p) => !/\/(Pods|build|public)(\/|$)/.test(p) });
    const root = pathToFileURL(`${dir}/`);
    assert.deepEqual(applyEdition("global", root), []);
    const files = applyEdition("cn", root);
    assert.equal(files.length, 2 + 5);
    const read = (p) => readFileSync(join(dir, p), "utf8");
    assert.equal((read("App.xcodeproj/project.pbxproj").match(/PRODUCT_BUNDLE_IDENTIFIER = ai\.prophey\.agentteams\.cn;/g) ?? []).length, 2);
    assert.doesNotMatch(read("App.xcodeproj/project.pbxproj"), /PRODUCT_BUNDLE_IDENTIFIER = ai\.prophey\.agentteams;/);
    assert.match(read("App/Info.plist"), new RegExp(`<key>CFBundleDisplayName</key>\\s*<string>${CN_NAME}</string>`));
    for (const lang of ["en", "ja", "ko", "zh-Hans", "zh-Hant"]) {
      assert.match(read(`App/${lang}.lproj/InfoPlist.strings`), new RegExp(`^"CFBundleDisplayName" = "${CN_NAME}";$`, "m"), lang);
    }
    assert.equal(read("App/App.entitlements"), readFileSync(new URL("App/App.entitlements", ios), "utf8"));
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test("the command lines: edition.mjs prints one field, apply-edition.mjs global changes nothing", () => {
  const run = (script, ...args) => execFileSync(process.execPath, [new URL(script, import.meta.url).pathname, ...args], { encoding: "utf8" }).trim();
  assert.equal(run("edition.mjs", "appId", "cn"), "ai.prophey.agentteams.cn");
  assert.equal(run("edition.mjs", "iosProfile", "global"), "Agent Teams App Store");
  assert.equal(run("apply-edition.mjs", "global"), "edition global: nothing to change");
});
