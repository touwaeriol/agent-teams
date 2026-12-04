import { mkdtempSync, mkdirSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { afterAll, beforeAll, describe, expect, it } from "vitest";
import { BUNDLE_ORIGIN, resolveBundleFile, toPublicUrl } from "./bundleProtocol";
import { deepLinkToUrl } from "./deeplink";
import { classifyLink, isSameOrigin } from "./navigation";
import { allowPermission } from "./permissions";

describe("bundleProtocol", () => {
  let root = "";

  beforeAll(() => {
    root = mkdtempSync(join(tmpdir(), "at-bundle-"));
    mkdirSync(join(root, "assets"), { recursive: true });
    writeFileSync(join(root, "index.html"), "<!doctype html><div id='app'></div>");
    writeFileSync(join(root, "assets", "app.js"), "console.log('ok');");
  });

  afterAll(() => {
    if (root) rmSync(root, { recursive: true, force: true });
  });

  it("serves exact files and falls back to index.html for extensionless SPA routes", () => {
    expect(resolveBundleFile("app://bundle/assets/app.js", root)).toBe(join(root, "assets", "app.js"));
    expect(resolveBundleFile("app://bundle/", root)).toBe(join(root, "index.html"));
    expect(resolveBundleFile("app://bundle/projects/p1/threads/3?tab=chat", root)).toBe(join(root, "index.html"));
  });

  it("returns null for missing assets, wrong origins, and traversal attempts", () => {
    expect(resolveBundleFile("app://bundle/assets/missing.js", root)).toBeNull();
    expect(resolveBundleFile("app://other/index.html", root)).toBeNull();
    expect(resolveBundleFile("https://agent.prophey.ai/index.html", root)).toBeNull();
    expect(resolveBundleFile("app://bundle/%2e%2e/secret", root)).toBeNull();
    expect(resolveBundleFile("app://bundle/a\\b", root)).toBeNull();
  });

  it("maps app://bundle URLs to the public server origin and works with navigation, deeplink and permissions", () => {
    expect(toPublicUrl("app://bundle/projects/p1?msg=7#top", "https://agent.prophey.ai/")).toBe("https://agent.prophey.ai/projects/p1?msg=7#top");
    expect(toPublicUrl("hello world", "https://agent.prophey.ai")).toBe("hello world");

    expect(isSameOrigin("app://bundle/projects/p1", BUNDLE_ORIGIN)).toBe(true);
    expect(classifyLink("app://bundle/settings/git", BUNDLE_ORIGIN)).toBe("app");
    expect(classifyLink("https://github.com/touwaeriol/agent-teams", BUNDLE_ORIGIN)).toBe("browser");
    expect(deepLinkToUrl("agentteams://projects/p1/threads/2", BUNDLE_ORIGIN)).toBe("app://bundle/projects/p1/threads/2");
    expect(allowPermission({ permission: "media", origin: "app://bundle/projects/p1", mediaTypes: ["audio"] }, BUNDLE_ORIGIN)).toBe(true);
  });
});
