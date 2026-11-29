import { describe, expect, it, vi } from "vitest";
import { mobilePickerUrl, switchServerAction } from "@/lib/clientShell";

const IOS = "Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Mobile/15E148 AgentTeamsApp/0.1.0";
const ANDROID = "Mozilla/5.0 (Linux; Android 15; Pixel 8) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0 Mobile Safari/537.36 AgentTeamsApp/0.1.0";
const BROWSER = "Mozilla/5.0 (Linux; Android 15; Pixel 8) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0 Mobile Safari/537.36";

describe("mobilePickerUrl", () => {
  it("points at the Capacitor origin of each platform", () => {
    expect(mobilePickerUrl(IOS)).toBe("capacitor://localhost/index.html?switch=1");
    expect(mobilePickerUrl(ANDROID)).toBe("https://localhost/index.html?switch=1");
  });
  it("is null in a browser", () => {
    expect(mobilePickerUrl(BROWSER)).toBeNull();
  });
});

describe("switchServerAction", () => {
  const win = (userAgent: string, desktop?: () => void) => ({ navigator: { userAgent }, location: { assign: vi.fn() }, agentTeamsDesktop: desktop ? { switchServer: desktop } : undefined });

  it("uses the desktop bridge when there is one", () => {
    const desktop = vi.fn();
    const w = win("Mozilla/5.0 Chrome/140 AgentTeamsDesktop/0.1.0", desktop);
    switchServerAction(w)!();
    expect(desktop).toHaveBeenCalledOnce();
    expect(w.location.assign).not.toHaveBeenCalled();
  });
  it("navigates to the picker in the mobile app", () => {
    const w = win(ANDROID);
    switchServerAction(w)!();
    expect(w.location.assign).toHaveBeenCalledWith("https://localhost/index.html?switch=1");
  });
  it("offers nothing in a plain browser", () => {
    expect(switchServerAction(win(BROWSER))).toBeNull();
  });
});
