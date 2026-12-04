// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from "vitest";
import { applyFontScale, FONT_SCALES, readFontScale } from "./fontScale";

afterEach(() => {
  localStorage.clear();
  document.documentElement.removeAttribute("style");
  delete document.documentElement.dataset.platform;
  vi.restoreAllMocks();
});

describe("readFontScale", () => {
  it("is 标准 (1) unless one of the four steps was saved", () => {
    expect(FONT_SCALES).toEqual([0.88, 1, 1.18, 1.35]);
    expect(readFontScale()).toBe(1);
    localStorage.setItem("fontScale", "1.35");
    expect(readFontScale()).toBe(1.35);
    localStorage.setItem("fontScale", "3");
    expect(readFontScale()).toBe(1);
  });
});

describe("applyFontScale: system size × the user's scale", () => {
  const root = document.documentElement;

  it("Android and desktop: --fs-user, multiplied with the shell's --fs in CSS", () => {
    root.dataset.platform = "android";
    root.style.setProperty("--fs", "1.3"); // the shell's fontScale
    applyFontScale(root, 1.18);
    expect(root.style.getPropertyValue("--fs-user")).toBe("1.18");
    expect(root.style.fontSize).toBe(""); // base.css: calc(100% * var(--fs) * var(--fs-user))
    expect(root.style.getPropertyValue("--fs")).toBe("1.3");
  });

  it("iOS: measures the Dynamic Type size and writes the product inline", () => {
    root.dataset.platform = "ios";
    vi.spyOn(window, "getComputedStyle").mockReturnValue({ fontSize: "19px" } as CSSStyleDeclaration); // a larger system text size
    applyFontScale(root, 1.35);
    expect(root.style.fontSize).toBe("25.65px");
  });

  it("re-measures without its own inline size or scale, and 标准 removes everything", () => {
    root.dataset.platform = "ios";
    const seen: string[] = [];
    vi.spyOn(window, "getComputedStyle").mockImplementation(() => {
      seen.push(root.style.fontSize + root.style.getPropertyValue("--fs-user"));
      return { fontSize: "17px" } as CSSStyleDeclaration;
    });
    applyFontScale(root, 1.18);
    applyFontScale(root, 0.88);
    expect(seen).toEqual(["", ""]);
    expect(root.style.fontSize).toBe("14.96px");
    applyFontScale(root, 1);
    expect(root.style.fontSize).toBe("");
    expect(root.style.getPropertyValue("--fs-user")).toBe("");
  });
});
