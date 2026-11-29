// Tests for the shared release check in clients/connect/updates.js (the mobile shell uses it).
import { createRequire } from "node:module";
import { describe, expect, it } from "vitest";

const U = createRequire(__filename)("../../clients/connect/updates.js") as {
  compare: (a: string, b: string) => number;
  newestRelease: (list: unknown, prefix: string, suffix: string) => { version: string; asset: string; notes: string } | null;
  result: (current: string, release: unknown) => { state: string; version: string; url?: string };
  due: (last: number, now: number) => boolean;
};

const rel = (tag: string, extra: object = {}) => ({ tag_name: tag, html_url: `https://github.com/r/${tag}`, body: `notes ${tag}`, assets: [{ name: "app.apk", browser_download_url: `https://dl/${tag}.apk` }], ...extra });

describe("updates", () => {
  it("compares versions numerically", () => {
    expect(U.compare("0.10.0", "0.9.9")).toBeGreaterThan(0);
    expect(U.compare("v1.0.0", "1.0.0")).toBe(0);
    expect(U.compare("junk", "0.0.1")).toBeLessThan(0);
  });
  it("picks the newest published release of the client", () => {
    const list = [rel("mobile-v0.2.0"), rel("mobile-v0.3.0", { prerelease: true }), rel("desktop-v9.0.0"), rel("mobile-v0.1.5")];
    expect(U.newestRelease(list, "mobile-v", ".apk")).toMatchObject({ version: "0.2.0", asset: "https://dl/mobile-v0.2.0.apk", notes: "notes mobile-v0.2.0" });
    expect(U.newestRelease([], "mobile-v", ".apk")).toBeNull();
  });
  it("says available only for a newer version", () => {
    const r = U.newestRelease([rel("mobile-v0.2.0")], "mobile-v", ".apk");
    expect(U.result("0.2.0", r)).toEqual({ state: "latest", version: "0.2.0" });
    expect(U.result("0.1.0", r)).toMatchObject({ state: "available", version: "0.2.0", url: "https://dl/mobile-v0.2.0.apk" });
  });
  it("checks at most once a day", () => {
    expect(U.due(0, 1000)).toBe(true);
    expect(U.due(1000, 1000 + 3600_000)).toBe(false);
    expect(U.due(1000, 1000 + 86_400_000)).toBe(true);
  });
});
