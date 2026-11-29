import assert from "node:assert/strict";
import { existsSync, readFileSync } from "node:fs";
import { test } from "node:test";
import { build, withHost } from "./build-www.mjs";

test("withHost loads host.js right before the page script", () => {
  const html = '<script src="servers.js"></script>\n    <script src="connect-page.js"></script>';
  assert.equal(withHost(html, "connect-page.js"), '<script src="servers.js"></script>\n    <script src="host.js"></script>\n    <script src="connect-page.js"></script>');
  assert.throws(() => withHost("<p></p>", "connect-page.js"));
});

test("build writes index.html and offline.html with host.js after servers.js", () => {
  build();
  const www = new URL("../www/", import.meta.url);
  for (const page of ["index.html", "offline.html"]) {
    const html = readFileSync(new URL(page, www), "utf8");
    assert.ok(html.indexOf("servers.js") < html.indexOf("host.js"), page);
  }
  assert.ok(!existsSync(new URL("connect.html", www)));
  assert.ok(!existsSync(new URL("README.md", www)));
});
