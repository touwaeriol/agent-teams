import { describe, expect, it } from "vitest";
import { BUNDLE_ORIGIN } from "./bundleProtocol";
import { normalizeLastPage, resumeUrl, sitePath } from "./lastPage";

const server = "https://agent.prophey.ai";
const thread = `${BUNDLE_ORIGIN}/projects/p1/threads/3?tab=files#m42`;

describe("sitePath", () => {
  it("keeps the path, query and hash of a site page", () => {
    expect(sitePath(thread, BUNDLE_ORIGIN)).toBe("/projects/p1/threads/3?tab=files#m42");
    expect(sitePath("http://127.0.0.1:5173/sessions/new", "http://127.0.0.1:5173")).toBe("/sessions/new");
  });
  it("is null for the shell's local pages and other sites", () => {
    expect(sitePath("file:///opt/app/dist/connect/settings.html?check=1", BUNDLE_ORIGIN)).toBeNull();
    expect(sitePath("https://github.com/login", BUNDLE_ORIGIN)).toBeNull();
    expect(sitePath("", BUNDLE_ORIGIN)).toBeNull();
  });
});

describe("normalizeLastPage", () => {
  it("keeps a server with a site path", () => {
    expect(normalizeLastPage({ server, path: "/projects/p1" })).toEqual({ server, path: "/projects/p1" });
  });
  it.each([null, {}, { server }, { server, path: "//evil.example/x" }, { server, path: "https://evil.example/" }, { server: "javascript:x", path: "/" }, { server, path: "/a\nb" }])("drops %j", (raw) => {
    expect(normalizeLastPage(raw)).toEqual({ server: null, path: null });
  });
});

describe("resumeUrl", () => {
  const saved = { server, path: sitePath(thread, BUNDLE_ORIGIN) };
  it("goes back to the page left on the same server (设置 / 检查更新 → 返回, next start)", () => {
    expect(resumeUrl(saved, server, BUNDLE_ORIGIN)).toBe(thread);
  });
  it("starts at home on another server or with nothing saved", () => {
    expect(resumeUrl(saved, "https://other.example", BUNDLE_ORIGIN)).toBe(`${BUNDLE_ORIGIN}/`);
    expect(resumeUrl(normalizeLastPage(null), server, BUNDLE_ORIGIN)).toBe(`${BUNDLE_ORIGIN}/`);
  });
  it("is null before a server is chosen", () => {
    expect(resumeUrl(saved, null, BUNDLE_ORIGIN)).toBeNull();
  });
});
