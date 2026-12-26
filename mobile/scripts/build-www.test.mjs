import assert from "node:assert/strict";
import { existsSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test } from "node:test";
import { pathToFileURL } from "node:url";
import { EDITIONS, edition } from "./edition.mjs";
import { build, buildInfo, withAppViewport, withBackLink, withHost, withSpaHost } from "./build-www.mjs";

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

test("withSpaHost injects root-absolute host scripts before the module entry", () => {
  const spa = '<!doctype html><head><script type="module" crossorigin src="/assets/index.js"></script></head>';
  const out = withSpaHost(spa);
  assert.ok(out.indexOf('src="/servers.js"') < out.indexOf('src="/build-info.js"'));
  assert.ok(out.indexOf('src="/build-info.js"') < out.indexOf('src="/host.js"'));
  assert.ok(out.indexOf('src="/host.js"') < out.indexOf('type="module"'));
});

test("withAppViewport locks the app at scale 1 so a focused input never zooms the page", () => {
  const html = '<meta name="viewport" content="width=device-width, initial-scale=1, viewport-fit=cover" />';
  const out = withAppViewport(html);
  assert.equal(out, '<meta name="viewport" content="width=device-width, initial-scale=1, viewport-fit=cover, maximum-scale=1, user-scalable=no" />');
  assert.equal(withAppViewport(out), out);
  assert.throws(() => withAppViewport("<head></head>"));
});

test("buildInfo records the version, the edition, its Bundle ID and privacy policy page", () => {
  assert.equal(
    buildInfo("0.2.0", edition("global")),
    'window.AgentTeamsBuild = {"version":"0.2.0","edition":"global","appId":"ai.prophey.agentteams","privacyPage":"privacy.html"};\n',
  );
  assert.equal(
    buildInfo("0.2.0", edition("cn")),
    'window.AgentTeamsBuild = {"version":"0.2.0","edition":"cn","appId":"ai.prophey.agentteams.cn","privacyPage":"privacy-cn.html"};\n',
  );
});

test("withBackLink gives the bundled privacy policy a way back", () => {
  const out = withBackLink("<body>\n<main>\n<h1>Privacy</h1>");
  assert.match(out, /<main>\n<nav class="muted"><a href="#" onclick="history\.back\(\); return false;">/);
  assert.throws(() => withBackLink("<body></body>"));
});

test("build bundles the Vue SPA as index.html and keeps connect/offline/settings pages alongside", () => {
  const defaultDist = new URL("../../web/dist/", import.meta.url);
  let fixture = null;
  if (!existsSync(new URL("index.html", defaultDist))) {
    fixture = mkdtempSync(join(tmpdir(), "agent-teams-web-dist-"));
    writeFileSync(
      join(fixture, "index.html"),
      '<!doctype html><html><head><meta name="viewport" content="width=device-width, initial-scale=1.0, viewport-fit=cover" /><script type="module" crossorigin src="/assets/index.js"></script></head><body><div id="app"></div></body></html>',
    );
  }
  try {
    build(fixture ? pathToFileURL(`${fixture}/`) : undefined);
  } finally {
    if (fixture) rmSync(fixture, { recursive: true, force: true });
  }
  const www = new URL("../www/", import.meta.url);
  const spa = readFileSync(new URL("index.html", www), "utf8");
  assert.ok(spa.indexOf('src="/servers.js"') < spa.indexOf('src="/host.js"'));
  assert.ok(spa.indexOf('src="/host.js"') < spa.indexOf('type="module"'));
  assert.match(spa, /viewport-fit=cover, maximum-scale=1, user-scalable=no/);

  for (const page of ["connect.html", "offline.html", "settings.html"]) {
    const html = readFileSync(new URL(page, www), "utf8");
    assert.ok(html.indexOf("servers.js") < html.indexOf("host.js"), page);
    assert.ok(html.indexOf("build-info.js") < html.indexOf("host.js"), page);
    assert.match(html, /maximum-scale=1, user-scalable=no/, page);
  }
  assert.match(readFileSync(new URL("build-info.js", www), "utf8"), new RegExp(`"version":.*"edition":"${edition().name}"`));
  assert.ok(!existsSync(new URL("README.md", www)));
});

test("every edition's privacy policy page ships in web/public; build gives the edition's page a back link", () => {
  for (const name of Object.keys(EDITIONS)) {
    assert.ok(existsSync(new URL(`../../web/public/${edition(name).privacyPage}`, import.meta.url)), name);
  }
  const fixture = mkdtempSync(join(tmpdir(), "agent-teams-web-dist-"));
  const page = '<!doctype html><html><head><meta name="viewport" content="width=device-width" /><script type="module" src="/a.js"></script></head><body><main>\n</main></body></html>';
  for (const f of ["index.html", "privacy.html", "privacy-cn.html"]) writeFileSync(join(fixture, f), page);
  const www = new URL("../www/", import.meta.url);
  try {
    build(pathToFileURL(`${fixture}/`), edition("cn"));
    assert.match(readFileSync(new URL("privacy-cn.html", www), "utf8"), /history\.back\(\)/);
    assert.doesNotMatch(readFileSync(new URL("privacy.html", www), "utf8"), /history\.back\(\)/);
    assert.match(
      readFileSync(new URL("build-info.js", www), "utf8"),
      /"edition":"cn","appId":"ai\.prophey\.agentteams\.cn","privacyPage":"privacy-cn\.html"/,
    );
  } finally {
    rmSync(fixture, { recursive: true, force: true });
  }
});
