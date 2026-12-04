import { readFileSync, writeFileSync } from "node:fs";
import { resolve } from "node:path";
import { describe, expect, it } from "vitest";
import { colorMixFallbackCss, hslToRgb, tokensOf } from "./colorMixFallback";

const read = (f: string) => readFileSync(resolve(__dirname, f), "utf8");

describe("color-mix fallback (iOS 15)", () => {
  it("converts tokens", () => {
    expect(hslToRgb("0 0% 100%").map(Math.round)).toEqual([255, 255, 255]);
    expect(hslToRgb("21 65% 47.5%").map(Math.round)).toEqual([200, 98, 42]); // --brand #C8622A
    expect(tokensOf(read("base.css"), ".dark")["--panel"]).toBe("228 22% 12%");
  });

  it("color-mix-fallback.css matches base.css and element.css", () => {
    const want = colorMixFallbackCss(read("base.css"), read("element.css"));
    const file = resolve(__dirname, "color-mix-fallback.css");
    if (process.env.UPDATE_COLOR_FALLBACK) writeFileSync(file, want);
    // Every color-mix() in element.css is one the generator understood (none silently skipped), × 2 themes.
    const mixes = read("element.css").match(/color-mix\(/g) ?? [];
    expect(want.match(/: #[0-9a-f]{6};/g)).toHaveLength(mixes.length * 2);
    expect(mixes).toHaveLength(30);
    expect(read("color-mix-fallback.css")).toBe(want);
  });
});
