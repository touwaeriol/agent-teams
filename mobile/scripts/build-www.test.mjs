import assert from "node:assert/strict";
import { existsSync, readFileSync } from "node:fs";
import { test } from "node:test";
import { build, buildInfo, withHost } from "./build-www.mjs";

test("withHost adds the missing host scripts right before the page script", () => {
  const html = '<script src="servers.js"></script>\n    <script src="connect-page.js"></script>';
  assert.equal(
    withHost(html, "connect-page.js"),
    '<script src="servers.js"></script>\n    <script src="updates.js"></script>\n    <script src="build-info.js"></script>\n    <script src="host.js"></script>\n    <script src="connect-page.js"></script>',
  );
  const withUpdates = '<script src="updates.js"></script>\n    <script src="settings-page.js"></script>';
  assert.equal((withHost(withUpdates, "settings-page.js").match(/updates\.js/g) ?? []).length, 1);
  assert.throws(() => withHost("<p></p>", "connect-page.js"));
});

test("buildInfo falls back to the direct channel", () => {
  assert.equal(buildInfo("0.2.0", "store"), 'window.AgentTeamsBuild = {"version":"0.2.0","channel":"store"};\n');
  assert.match(buildInfo("0.2.0", undefined), /"channel":"direct"/);
});

test("build writes every page with host.js after servers.js", () => {
  build({ MOBILE_CHANNEL: "store" });
  const www = new URL("../www/", import.meta.url);
  for (const page of ["index.html", "offline.html", "settings.html", "update.html"]) {
    const html = readFileSync(new URL(page, www), "utf8");
    assert.ok(html.indexOf("servers.js") < html.indexOf("host.js"), page);
    assert.ok(html.indexOf("updates.js") < html.indexOf("host.js"), page);
  }
  assert.match(readFileSync(new URL("build-info.js", www), "utf8"), /"channel":"store"/);
  assert.ok(!existsSync(new URL("connect.html", www)));
  assert.ok(!existsSync(new URL("README.md", www)));
});
