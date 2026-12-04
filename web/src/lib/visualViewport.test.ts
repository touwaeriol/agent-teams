// @vitest-environment jsdom
import { afterEach, describe, expect, it } from "vitest";
import { applyViewportBox, keyboardBox, KEYBOARD_MIN_PX, trackVisualViewport } from "./visualViewport";

const vv = (height: number, offsetTop = 0, scale = 1) => ({ height, offsetTop, scale });

describe("keyboardBox", () => {
  it("is null without a visual viewport, for browser chrome and while pinch-zoomed", () => {
    expect(keyboardBox(852, null)).toBeNull();
    expect(keyboardBox(852, vv(852 - KEYBOARD_MIN_PX + 1))).toBeNull();
    expect(keyboardBox(852, vv(400, 0, 2))).toBeNull();
  });
  it("is the visible part above the keyboard, offset by the pan", () => {
    expect(keyboardBox(852, vv(516.4, 120.6))).toEqual({ top: 121, height: 516 });
    expect(keyboardBox(852, vv(516, -3))).toEqual({ top: 0, height: 516 });
  });
});

describe("trackVisualViewport", () => {
  const root = document.documentElement;
  afterEach(() => applyViewportBox(root, null));

  function fakeWindow(innerHeight: number) {
    const target = new EventTarget() as EventTarget & { height: number; offsetTop: number; scale: number };
    Object.assign(target, vv(innerHeight));
    return { win: { innerHeight, visualViewport: target, document } as unknown as Window, vv: target };
  }

  it("publishes the box while the keyboard is up and clears it after", () => {
    const { win, vv: v } = fakeWindow(852);
    const stop = trackVisualViewport(win);
    expect(root.dataset.keyboard).toBeUndefined();

    Object.assign(v, { height: 500, offsetTop: 40 });
    v.dispatchEvent(new Event("resize"));
    expect(root.dataset.keyboard).toBe("");
    expect(root.style.getPropertyValue("--vv-top")).toBe("40px");
    expect(root.style.getPropertyValue("--vv-height")).toBe("500px");

    Object.assign(v, { offsetTop: 0 });
    v.dispatchEvent(new Event("scroll"));
    expect(root.style.getPropertyValue("--vv-top")).toBe("0px");

    Object.assign(v, { height: 852 });
    v.dispatchEvent(new Event("resize"));
    expect(root.dataset.keyboard).toBeUndefined();
    expect(root.style.getPropertyValue("--vv-height")).toBe("");

    Object.assign(v, { height: 500 });
    v.dispatchEvent(new Event("resize"));
    stop();
    expect(root.dataset.keyboard).toBeUndefined();
    v.dispatchEvent(new Event("resize"));
    expect(root.dataset.keyboard).toBeUndefined();
  });

  it("does nothing where visualViewport is missing", () => {
    const stop = trackVisualViewport({ innerHeight: 800, visualViewport: null, document } as unknown as Window);
    stop();
    expect(root.dataset.keyboard).toBeUndefined();
  });
});
