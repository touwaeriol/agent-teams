import assert from "node:assert/strict";
import { existsSync, readFileSync } from "node:fs";
import { test } from "node:test";
import { build, buildInfo, withHost } from "./build-www.mjs";

test("withHost adds the missing host scripts right before the page script", () => {
  const html = '<script src="servers.js"></script>\n    <script src="connect-page.js"></script>';
  assert.equal(
    withHost(html, "connect-page.js"),
    '<script src="servers.js"></script>\n    <script src="build-info.js"></script>\n    <script src="host.js"></script>\n    <script src="connect-page.js"></script>',
  );
  const withHostAlready = '<script src="host.js"></script>\n    <script src="settings-page.js"></script>';
  assert.equal((withHost(withHostAlready, "settings-page.js").match(/host\.js/g) ?? []).length, 1);
  assert.throws(() => withHost("<p></p>", "connect-page.js"));
});

test("buildInfo records the version", () => {
  assert.equal(buildInfo("0.2.0"), 'window.AgentTeamsBuild = {"version":"0.2.0"};\n');
});

test("build writes every page with host.js after servers.js", () => {
  build();
  const www = new URL("../www/", import.meta.url);
  for (const page of ["index.html", "offline.html", "settings.html"]) {
    const html = readFileSync(new URL(page, www), "utf8");
    assert.ok(html.indexOf("servers.js") < html.indexOf("host.js"), page);
    assert.ok(html.indexOf("build-info.js") < html.indexOf("host.js"), page);
  }
  assert.match(readFileSync(new URL("build-info.js", www), "utf8"), /"version":/);
  assert.ok(!existsSync(new URL("connect.html", www)));
  assert.ok(!existsSync(new URL("README.md", www)));
});
