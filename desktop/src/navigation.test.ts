import { describe, expect, it } from "vitest";
import { canOpenExternal, classifyLink, isSameOrigin, staysInWindow } from "./navigation";

const app = "https://agent.prophey.ai";

describe("classifyLink", () => {
  it.each([
    ["https://agent.prophey.ai/projects/p1/threads/3/full", "app"],
    ["https://agent.prophey.ai", "app"],
    ["https://agent.prophey.ai:443/login", "app"],
    ["https://github.com/touwaeriol/agent-teams/pull/1", "flow"],
    ["https://github.com/session", "flow"],
    ["https://docs.github.com/x", "browser"],
    ["http://agent.prophey.ai/login", "browser"], // other scheme = other origin
    ["https://agent.prophey.ai.evil.example/", "browser"],
    ["https://rustfs.prophey.ai/bucket/x", "browser"],
    ["file:///etc/passwd", "deny"],
    ["javascript:alert(1)", "deny"],
    ["mailto:a@b.c", "browser"],
    ["MAILTO:a@b.c", "browser"],
    ["agentteams://projects/x", "deny"],
    ["about:blank", "deny"],
    ["", "deny"],
  ])("%s → %s", (url, want) => expect(classifyLink(url, app)).toBe(want));
});

it("isSameOrigin works for a local dev server", () => {
  expect(isSameOrigin("http://127.0.0.1:5173/sessions/new", "http://127.0.0.1:5173")).toBe(true);
  expect(isSameOrigin("http://127.0.0.1:5174/", "http://127.0.0.1:5173")).toBe(false);
});

it("only the site and flow pages stay in the window", () => {
  expect(staysInWindow(classifyLink("https://github.com/apps/x/installations/new", app))).toBe(true);
  expect(staysInWindow(classifyLink("https://agent.prophey.ai/settings", app))).toBe(true);
  expect(staysInWindow(classifyLink("https://example.com/", app))).toBe(false);
  expect(staysInWindow(classifyLink("file:///etc/passwd", app))).toBe(false);
});

it("canOpenExternal allows http, https and mailto regardless of origin, and denies unsafe schemes", () => {
  expect(canOpenExternal("https://agent.prophey.ai/projects/p1")).toBe(true);
  expect(canOpenExternal("https://github.com/touwaeriol/agent-teams")).toBe(true);
  expect(canOpenExternal("http://127.0.0.1:5173/")).toBe(true);
  expect(canOpenExternal("mailto:a@b.c")).toBe(true);
  expect(canOpenExternal("file:///etc/passwd")).toBe(false);
  expect(canOpenExternal("javascript:alert(1)")).toBe(false);
  expect(canOpenExternal("agentteams://projects/x")).toBe(false);
  expect(canOpenExternal("")).toBe(false);
});
