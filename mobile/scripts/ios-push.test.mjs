import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { createRequire } from "node:module";
import { test } from "node:test";
import { fileURLToPath } from "node:url";

const require = createRequire(import.meta.url);
const plist = require("plist");
const xcode = require("xcode");

const iosDir = new URL("../ios/App/", import.meta.url);
const read = (rel) => readFileSync(new URL(rel, iosDir), "utf8");

test("App.entitlements and Info.plist enable APNs and remote-notification background mode", () => {
  const entitlements = plist.parse(read("App/App.entitlements"));
  assert.equal(entitlements["aps-environment"], "development");

  const info = plist.parse(read("App/Info.plist"));
  assert.ok(Array.isArray(info.UIBackgroundModes), "Info.plist lacks UIBackgroundModes");
  assert.ok(info.UIBackgroundModes.includes("remote-notification"));
});

test("project.pbxproj and CapApp-SPM wire entitlements, push plugin, and signing invariants", () => {
  const pbxPath = fileURLToPath(new URL("App.xcodeproj/project.pbxproj", iosDir));
  const pbxRaw = readFileSync(pbxPath, "utf8");

  // CI (.github/workflows/mobile.yml) requires exactly 2 CODE_SIGN_STYLE = Automatic; lines.
  assert.equal((pbxRaw.match(/CODE_SIGN_STYLE = Automatic;/g) ?? []).length, 2);
  assert.equal((pbxRaw.match(/CODE_SIGN_ENTITLEMENTS = App\/App\.entitlements;/g) ?? []).length, 2);
  assert.doesNotMatch(pbxRaw, /App\.entitlements in Resources/);

  const proj = xcode.project(pbxPath);
  proj.parseSync();
  assert.ok(proj.hasFile("AgentTeamsPushPlugin.swift"));
  assert.ok(proj.hasFile("App.entitlements"));
  assert.match(pbxRaw, /\/\* AgentTeamsPushPlugin\.swift in Sources \*\//);

  const spm = read("CapApp-SPM/Package.swift");
  assert.match(spm, /\.package\(name: "CapacitorPushNotifications", path: "\.\.\/\.\.\/\.\.\/node_modules\/@capacitor\/push-notifications"\)/);
  assert.match(spm, /\.product\(name: "CapacitorPushNotifications", package: "CapacitorPushNotifications"\)/);
});
