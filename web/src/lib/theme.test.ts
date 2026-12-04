// @vitest-environment jsdom
import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { nextTick } from "vue";
import { describe, expect, it, vi } from "vitest";

describe("theme", () => {
  it("keeps the theme-color meta in step with the theme, with the same colours as index.html", async () => {
    localStorage.clear();
    const metas = ["light", "dark"].map((scheme) => Object.assign(document.createElement("meta"), { name: "theme-color", media: `(prefers-color-scheme: ${scheme})` }));
    document.head.append(...metas);
    const contents = () => metas.map((m) => m.content);
    const setTheme = vi.fn();
    Object.assign(window, { agentTeamsHost: { setTheme } });
    const { THEME_COLOR, useTheme } = await import("./theme");

    expect(contents()).toEqual([THEME_COLOR.light, THEME_COLOR.light]);
    useTheme().setTheme("dark");
    await nextTick();
    expect(contents()).toEqual([THEME_COLOR.dark, THEME_COLOR.dark]);
    expect(document.documentElement.classList.contains("dark")).toBe(true);
    useTheme().setTheme("light");
    await nextTick();
    expect(contents()).toEqual([THEME_COLOR.light, THEME_COLOR.light]);
    expect(setTheme.mock.calls).toEqual([["light"], ["dark"], ["light"]]); // the mobile app's status bar follows

    const html = readFileSync(resolve(__dirname, "../../index.html"), "utf8");
    expect(html).toContain(`media="(prefers-color-scheme: light)" content="${THEME_COLOR.light}"`);
    expect(html).toContain(`media="(prefers-color-scheme: dark)" content="${THEME_COLOR.dark}"`);
    expect(html).toContain(`m.content = "${THEME_COLOR.dark}"`);
  });
});
