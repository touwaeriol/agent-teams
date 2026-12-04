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

describe("image viewer safe areas in element.css", () => {
  it.each([
    [".el-image-viewer__wrapper .el-image-viewer__close", "top: calc(40px + var(--safe-top)); right: calc(40px + var(--safe-right))"],
    [".el-image-viewer__wrapper .el-image-viewer__btn.at-viewer-copy", "right: calc(96px + var(--safe-right))"],
    [".el-image-viewer__wrapper .el-image-viewer__prev", "left: calc(40px + var(--safe-left))"],
    [".el-image-viewer__wrapper .el-image-viewer__next", "right: calc(40px + var(--safe-right))"],
    [".el-image-viewer__wrapper .el-image-viewer__actions", "bottom: calc(30px + var(--safe-bottom))"],
  ])("%s", (selector, decl) => expect(rule(selector)).toContain(decl));
});
