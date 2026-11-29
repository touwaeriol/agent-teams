import { describe, expect, it } from "vitest";
import { canInstallUpdates, desktopUserAgent, devServerOverride } from "./config";

describe("devServerOverride", () => {
  it("ignores AGENT_TEAMS_URL in a packaged build", () => {
    expect(devServerOverride({ AGENT_TEAMS_URL: "https://phish.example" }, true)).toBeNull();
  });
  it("is null without AGENT_TEAMS_URL", () => {
    expect(devServerOverride({})).toBeNull();
    expect(devServerOverride({ AGENT_TEAMS_URL: "  " })).toBeNull();
  });
  it("takes AGENT_TEAMS_URL as an origin when it is http(s)", () => {
    expect(devServerOverride({ AGENT_TEAMS_URL: "http://127.0.0.1:5173/projects" })).toBe("http://127.0.0.1:5173");
  });
  it("ignores other schemes and garbage", () => {
    expect(devServerOverride({ AGENT_TEAMS_URL: "file:///etc/passwd" })).toBeNull();
    expect(devServerOverride({ AGENT_TEAMS_URL: "javascript:alert(1)" })).toBeNull();
    expect(devServerOverride({ AGENT_TEAMS_URL: "not a url" })).toBeNull();
  });
});

it("desktopUserAgent appends the product token", () => {
  expect(desktopUserAgent("Mozilla/5.0 Chrome/140", "0.1.0")).toBe("Mozilla/5.0 Chrome/140 AgentTeamsDesktop/0.1.0");
});

it("an unsigned Mac build does not install updates itself", () => {
  expect(canInstallUpdates("darwin", {})).toBe(false);
  expect(canInstallUpdates("darwin", { macSigned: true })).toBe(true);
  expect(canInstallUpdates("win32", {})).toBe(true);
});
