import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { describe, expect, it } from "vitest";

// Element controls with a fixed size of their own reach --touch-min on phones and tablets (0 on the desktop, so
// max() keeps the desktop size). jsdom does not compute max(), so this reads the rules.
const css = readFileSync(resolve(__dirname, "element.css"), "utf8");
const rule = (selector: string) => new RegExp(`^${selector.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")} \\{([^}]*)\\}`, "m").exec(css)?.[1] ?? "";

describe("touch sizes in element.css", () => {
  it.each([
    [".at-combobox .el-select__wrapper", "min-height: max(40px, var(--touch-min))"],
    [".at-tag-input.el-input-tag", "min-height: max(40px, var(--touch-min))"],
    [".el-button.is-circle", "width: max(36px, var(--touch-min)); height: max(36px, var(--touch-min))"],
    // Taller than the default button (--touch-min) on touch platforms, 42px on the desktop.
    [".el-button--large", "height: max(42px, calc(var(--touch-min) + 6px))"],
  ])("%s", (selector, decl) => expect(rule(selector)).toContain(decl));
});
