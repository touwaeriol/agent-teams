// The iOS system UI (file picker menu, permission prompts) follows the app's declared
// localizations: without zh-Hans it stays English on a Chinese phone.
import assert from "node:assert/strict";
import { existsSync, readFileSync } from "node:fs";
import { createRequire } from "node:module";
import { test } from "node:test";

const require = createRequire(import.meta.url);
const plist = require("plist");

const app = new URL("../ios/App/", import.meta.url);
const read = (path) => readFileSync(new URL(path, app), "utf8");
const regions = ["en", "zh-Hans", "zh-Hant", "ja", "ko"];
const permissions = ["NSCameraUsageDescription", "NSPhotoLibraryUsageDescription", "NSMicrophoneUsageDescription"];

test("the Xcode project declares and bundles every region", () => {
  const pbx = read("App.xcodeproj/project.pbxproj");
  const known = pbx.match(/knownRegions = \(([^)]*)\)/)[1];
  for (const r of regions) {
    assert.match(known, new RegExp(`"?${r}"?,`), `knownRegions lacks ${r}`);
    assert.match(pbx, new RegExp(`path = "?${r}\\.lproj/InfoPlist\\.strings"?;`), `${r} InfoPlist.strings not in the project`);
  }
  assert.match(pbx, /\/\* InfoPlist\.strings in Resources \*\/,/, "InfoPlist.strings not in the Resources phase");
});

test("each region translates every permission prompt in Info.plist", () => {
  const plist = read("App/Info.plist");
  for (const key of permissions) assert.ok(plist.includes(`<key>${key}</key>`), `Info.plist lacks ${key}`);
  for (const r of regions) {
    const file = new URL(`App/${r}.lproj/InfoPlist.strings`, app);
    assert.ok(existsSync(file), `${r}.lproj/InfoPlist.strings missing`);
    const strings = readFileSync(file, "utf8");
    for (const key of permissions) assert.match(strings, new RegExp(`^"${key}" = ".+";$`, "m"), `${r} lacks ${key}`);
  }
});

test("App target bundles a valid PrivacyInfo.xcprivacy manifest", () => {
  const pbx = read("App.xcodeproj/project.pbxproj");
  assert.match(pbx, /\/\* PrivacyInfo\.xcprivacy in Resources \*\/,/, "PrivacyInfo.xcprivacy not in the Resources phase");
  const manifest = plist.parse(read("App/PrivacyInfo.xcprivacy"));
  assert.equal(manifest.NSPrivacyTracking, false);
  assert.deepEqual(manifest.NSPrivacyTrackingDomains, []);
  assert.ok(Array.isArray(manifest.NSPrivacyAccessedAPITypes));
  assert.ok(Array.isArray(manifest.NSPrivacyCollectedDataTypes) && manifest.NSPrivacyCollectedDataTypes.length > 0);
  for (const entry of manifest.NSPrivacyCollectedDataTypes) {
    assert.equal(entry.NSPrivacyCollectedDataTypeTracking, false);
    assert.ok(Array.isArray(entry.NSPrivacyCollectedDataTypePurposes) && entry.NSPrivacyCollectedDataTypePurposes.length > 0);
  }
});
