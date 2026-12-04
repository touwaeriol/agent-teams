// @vitest-environment jsdom
import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { nextTick } from "vue";
import { describe, expect, it } from "vitest";

describe("theme", () => {
  it("keeps the theme-color meta in step with the theme, with the same colours as index.html", async () => {
    localStorage.clear();
    const meta = Object.assign(document.createElement("meta"), { name: "theme-color" });
    document.head.appendChild(meta);
    const { THEME_COLOR, useTheme } = await import("./theme");

    expect(meta.content).toBe(THEME_COLOR.light);
    useTheme().setTheme("dark");
    await nextTick();
    expect(meta.content).toBe(THEME_COLOR.dark);
    expect(document.documentElement.classList.contains("dark")).toBe(true);
    useTheme().setTheme("light");
    await nextTick();
    expect(meta.content).toBe(THEME_COLOR.light);

    const html = readFileSync(resolve(__dirname, "../../index.html"), "utf8");
    expect(html).toContain(`name="theme-color" content="${THEME_COLOR.light}"`);
    expect(html).toContain(`.content = "${THEME_COLOR.dark}"`);
  });
});
