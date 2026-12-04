// @vitest-environment jsdom
import { afterEach, describe, expect, it } from "vitest";
import { HOST_DISPLAY_EVENT } from "./host";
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

describe("keyboardBox with the app shell's keyboard height", () => {
  it("iOS (resize none: nothing shrinks) keeps the part above the keyboard", () => {
    expect(keyboardBox(852, vv(852), 336)).toEqual({ top: 0, height: 516 });
  });
  it("Android (the whole WebView shrinks, innerHeight too) keeps the shrunk height", () => {
    expect(keyboardBox(500, vv(500), 352, 852)).toEqual({ top: 0, height: 500 });
  });
  it("is null once the shell says the keyboard is down, whatever the visual viewport says", () => {
    expect(keyboardBox(852, vv(400), 0)).toBeNull();
  });
});

describe("trackVisualViewport", () => {
  const root = document.documentElement;
  afterEach(() => applyViewportBox(root, null));

  function fakeWindow(innerHeight: number) {
    const target = new EventTarget() as EventTarget & { height: number; offsetTop: number; scale: number };
    Object.assign(target, vv(innerHeight));
    return { win: Object.assign(new EventTarget(), { innerHeight, visualViewport: target, document }) as unknown as Window, vv: target };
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

  it("follows the app shell's keyboard on Android, where innerHeight shrinks with the visual viewport", () => {
    const { win, vv: v } = fakeWindow(852);
    let keyboard = 0;
    Object.assign(win, { agentTeamsHost: { display: () => ({ keyboard }) } });
    const stop = trackVisualViewport(win);

    keyboard = 352;
    win.dispatchEvent(new Event(HOST_DISPLAY_EVENT));
    expect(root.dataset.keyboard).toBe("");
    expect(root.style.getPropertyValue("--vv-height")).toBe("500px");

    Object.assign(win, { innerHeight: 500 });
    Object.assign(v, { height: 500 });
    v.dispatchEvent(new Event("resize"));
    expect(root.style.getPropertyValue("--vv-height")).toBe("500px");

    keyboard = 0;
    win.dispatchEvent(new Event(HOST_DISPLAY_EVENT));
    expect(root.dataset.keyboard).toBeUndefined();
    stop();
  });

  it("does nothing where visualViewport is missing", () => {
    const stop = trackVisualViewport(Object.assign(new EventTarget(), { innerHeight: 800, visualViewport: null, document }) as unknown as Window);
    stop();
    expect(root.dataset.keyboard).toBeUndefined();
  });
});
