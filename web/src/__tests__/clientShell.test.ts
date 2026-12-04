import { describe, expect, it, vi } from "vitest";
import { clientShell, mobileShellOrigin } from "@/lib/clientShell";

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
  it("is null in a browser and in the desktop client (its settings live in the app menu)", () => {
    expect(clientShell(win(BROWSER))).toBeNull();
    expect(clientShell(win(DESKTOP))).toBeNull();
  });
});
