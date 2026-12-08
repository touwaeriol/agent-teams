import { afterEach, describe, expect, it, vi } from "vitest";
import {
  CLIENT_DOWNLOAD_URL,
  clientShell,
  currentServerHost,
  mobileShellOrigin,
  offersClientDownload,
  OFFICIAL_PRIVACY_URL,
  privacyPolicyUrl,
} from "@/lib/clientShell";
import { configureRuntimeForTests } from "@/lib/runtimeOrigin";

const IOS = "Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Mobile/15E148 AgentTeamsApp/0.1.0";
const ANDROID = "Mozilla/5.0 (Linux; Android 15; Pixel 8) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0 Mobile Safari/537.36 AgentTeamsApp/0.1.0";
const BROWSER = "Mozilla/5.0 (Linux; Android 15; Pixel 8) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0 Mobile Safari/537.36";
const DESKTOP = "Mozilla/5.0 Chrome/140 AgentTeamsDesktop/0.1.0";

describe("mobileShellOrigin", () => {
  it("is the Capacitor origin of each platform", () => {
    expect(mobileShellOrigin(IOS)).toBe("capacitor://localhost");
    expect(mobileShellOrigin(ANDROID)).toBe("https://localhost");
  });
  it("is null in a browser", () => {
    expect(mobileShellOrigin(BROWSER)).toBeNull();
  });
});

describe("clientShell", () => {
  const win = (userAgent: string) => ({ navigator: { userAgent }, location: { assign: vi.fn() } });

  it("opens the local pages in the mobile app", () => {
    const w = win(ANDROID);
    const c = clientShell(w)!;
    c.switchServer();
    c.openSettings();
    expect(w.location.assign).toHaveBeenNthCalledWith(1, "https://localhost/connect.html?switch=1");
    expect(w.location.assign).toHaveBeenNthCalledWith(2, "https://localhost/settings.html");
  });
  it("opens 更新与版本 checking right away: through the host, or with ?check=1", () => {
    const w = win(ANDROID);
    clientShell(w)!.openSettings(true);
    expect(w.location.assign).toHaveBeenCalledWith("https://localhost/settings.html?check=1");
    const showSettings = vi.fn();
    const hosted = { ...win(ANDROID), agentTeamsHost: { showSettings } };
    clientShell(hosted)!.openSettings(true);
    clientShell(hosted)!.openSettings();
    expect(showSettings.mock.calls).toEqual([[{ check: true }], [{ check: false }]]);
  });
  it("is null in a browser and in the desktop client (its settings live in the app menu)", () => {
    expect(clientShell(win(BROWSER))).toBeNull();
    expect(clientShell(win(DESKTOP))).toBeNull();
  });
});

describe("offersClientDownload", () => {
  it("offers the GitHub release on the web only, never inside a client", () => {
    expect(offersClientDownload("browser")).toBe(true);
    expect(offersClientDownload("pwa")).toBe(true);
    expect(offersClientDownload("app")).toBe(false);
    expect(CLIENT_DOWNLOAD_URL).toBe("https://github.com/touwaeriol/agent-teams/releases/latest");
  });
});

describe("currentServerHost and privacyPolicyUrl", () => {
  afterEach(() => configureRuntimeForTests());

  it("returns the connected server host and privacy URL inside native clients instead of localhost", () => {
    expect(currentServerHost({ host: "localhost:5173" })).toBe("localhost:5173");
    expect(privacyPolicyUrl()).toBe("/privacy.html");

    configureRuntimeForTests({ native: true, origin: "https://agent.prophey.ai" });
    expect(currentServerHost({ host: "localhost" })).toBe("agent.prophey.ai");
    expect(privacyPolicyUrl()).toBe("https://agent.prophey.ai/privacy.html");

    configureRuntimeForTests({ native: true, origin: "" });
    expect(privacyPolicyUrl()).toBe(OFFICIAL_PRIVACY_URL);
  });

  it("falls back to the privacy policy bundled in the China edition, never the official one", () => {
    vi.stubGlobal("AgentTeamsBuild", { version: "2.1.0", edition: "cn", privacyPage: "privacy-cn.html" });
    try {
      configureRuntimeForTests({ native: true, origin: "" });
      expect(privacyPolicyUrl()).toBe("/privacy-cn.html");
      configureRuntimeForTests({ native: true, origin: "https://agent.example.com" });
      expect(privacyPolicyUrl()).toBe("https://agent.example.com/privacy.html");
    } finally {
      vi.unstubAllGlobals();
    }
  });
});
