// @vitest-environment jsdom
import { describe, expect, it } from "vitest";
import { applyPlatform, detect, detectPlatform, detectShell, readEnv, type PlatformEnv } from "./platform";

const UA = {
  iphone: "Mozilla/5.0 (iPhone; CPU iPhone OS 17_5 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.5 Mobile/15E148 Safari/604.1",
  ipad: "Mozilla/5.0 (iPad; CPU OS 15_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Mobile/15E148",
  mac: "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.5 Safari/605.1.15",
  android: "Mozilla/5.0 (Linux; Android 14; Pixel 7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0 Mobile Safari/537.36",
  windows: "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0 Safari/537.36",
};
const env = (over: Partial<PlatformEnv>): PlatformEnv => ({ userAgent: UA.windows, maxTouchPoints: 0, standalone: false, desktopClient: false, ...over });

describe("detectPlatform", () => {
  it.each([
    ["iPhone Safari", env({ userAgent: UA.iphone, maxTouchPoints: 5 }), "ios"],
    ["iPad (mobile UA)", env({ userAgent: UA.ipad, maxTouchPoints: 5 }), "ios"],
    ["iPadOS asking for the desktop site", env({ userAgent: UA.mac, maxTouchPoints: 5 }), "ios"],
    ["a Mac", env({ userAgent: UA.mac }), "desktop"],
    ["Android Chrome", env({ userAgent: UA.android, maxTouchPoints: 5 }), "android"],
    ["UA-CH platform", env({ userAgent: UA.windows, uaPlatform: "Android" }), "android"],
    ["Windows", env({}), "desktop"],
    ["the app's Capacitor global wins", env({ userAgent: UA.mac, capacitor: "ios" }), "ios"],
    ["Capacitor on the web is not a platform", env({ userAgent: UA.android, capacitor: "web" }), "android"],
  ])("%s", (_name, e, want) => expect(detectPlatform(e)).toBe(want));
});

describe("detectShell", () => {
  it("app: native Capacitor, the mobile shell's UA token, the desktop client", () => {
    expect(detectShell(env({ capacitor: "android" }))).toBe("app");
    expect(detectShell(env({ userAgent: `${UA.iphone} AgentTeamsApp/0.1.0` }))).toBe("app");
    expect(detectShell(env({ desktopClient: true }))).toBe("app");
  });
  it("pwa when installed, else browser", () => {
    expect(detectShell(env({ userAgent: UA.iphone, standalone: true }))).toBe("pwa");
    expect(detectShell(env({ userAgent: UA.iphone }))).toBe("browser");
  });
  it("detect combines both", () => {
    expect(detect(env({ userAgent: `${UA.android} AgentTeamsApp/0.1.0` }))).toEqual({ platform: "android", shell: "app" });
  });
});

describe("readEnv / applyPlatform", () => {
  it("reads the window and marks <html>", () => {
    const win = ({
      navigator: { userAgent: `${UA.mac} AgentTeamsDesktop/0.2.0`, maxTouchPoints: 0, standalone: undefined },
      matchMedia: (q: string) => ({ matches: q === "(display-mode: standalone)" }),
      Capacitor: { getPlatform: () => "web" },
    }) as unknown as Window;
    const e = readEnv(win);
    expect(e).toMatchObject({ desktopClient: true, standalone: true, capacitor: "web", maxTouchPoints: 0 });
    const info = detect(e);
    expect(info).toEqual({ platform: "desktop", shell: "app" });
    applyPlatform(document.documentElement, info);
    expect(document.documentElement.dataset).toMatchObject({ platform: "desktop", shell: "app" });
  });
});

describe("usePlatform", () => {
  it("detects on first use when initPlatform has not run", async () => {
    const { usePlatform, isTouchPlatform } = await import("./platform");
    expect(usePlatform()).toEqual({ platform: "desktop", shell: "browser" }); // jsdom: no touch, plain UA
    expect(isTouchPlatform()).toBe(false);
    expect(isTouchPlatform({ platform: "ios", shell: "app" })).toBe(true);
  });
});
