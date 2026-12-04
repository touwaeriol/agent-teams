// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from "vitest";
import { HOST_DISPLAY_EVENT } from "./host";
import { applyViewportBox, keyboardBox, KEYBOARD_MIN_PX, KEYBOARD_MOVE_MS, trackVisualViewport } from "./visualViewport";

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

describe("keyboardBox with the app shell's keyboard", () => {
  const ios = (height: number) => ({ height, overlays: true });
  const android = (height: number) => ({ height, overlays: false });
  it("iOS (resize none: the keyboard covers the WebView) keeps the part above it", () => {
    expect(keyboardBox(852, vv(852), ios(336))).toEqual({ top: 0, height: 516 });
  });
  it("Android (the WebView shrank, innerHeight too) keeps all of it", () => {
    expect(keyboardBox(500, vv(500), android(352))).toEqual({ top: 0, height: 500 });
  });
  it("follows a panned visual viewport (offsetTop > 0)", () => {
    expect(keyboardBox(852, vv(852, 60), ios(336))).toEqual({ top: 60, height: 516 });
    expect(keyboardBox(852, vv(400, 60), ios(336))).toEqual({ top: 60, height: 400 });
  });
  it("is null once the shell says the keyboard is down, whatever the visual viewport says", () => {
    expect(keyboardBox(852, vv(400), android(0))).toBeNull();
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

  function withShell(win: Window, keyboard: { height: number; overlays: boolean }) {
    Object.assign(win, { agentTeamsHost: { display: () => ({ keyboard }) } });
    return (height: number) => {
      keyboard.height = height;
      win.dispatchEvent(new Event(HOST_DISPLAY_EVENT));
    };
  }
  const height = () => root.style.getPropertyValue("--vv-height");

  it("Android: the WebView shrinks before the keyboard event arrives", () => {
    const { win, vv: v } = fakeWindow(852);
    const show = withShell(win, { height: 0, overlays: false });
    const stop = trackVisualViewport(win);

    Object.assign(win, { innerHeight: 500 });
    Object.assign(v, { height: 500 });
    v.dispatchEvent(new Event("resize"));
    expect(root.dataset.keyboard).toBeUndefined();
    show(352);
    expect(root.dataset.keyboard).toBe("");
    expect(height()).toBe("500px");

    show(0);
    Object.assign(win, { innerHeight: 852 });
    Object.assign(v, { height: 852 });
    v.dispatchEvent(new Event("resize"));
    expect(root.dataset.keyboard).toBeUndefined();
    stop();
  });

  it("Android: the keyboard event arrives before the WebView shrinks", () => {
    const { win, vv: v } = fakeWindow(852);
    const show = withShell(win, { height: 0, overlays: false });
    const stop = trackVisualViewport(win);
    show(352);
    expect(root.dataset.keyboard).toBe("");
    Object.assign(win, { innerHeight: 500 });
    Object.assign(v, { height: 500 });
    v.dispatchEvent(new Event("resize"));
    expect(height()).toBe("500px");
    stop();
  });

  it("iOS: rotating with the keyboard up follows the new window and keyboard height", () => {
    const { win, vv: v } = fakeWindow(852);
    const show = withShell(win, { height: 0, overlays: true });
    const stop = trackVisualViewport(win);
    show(336);
    expect(height()).toBe("516px");

    Object.assign(win, { innerHeight: 393 });
    Object.assign(v, { height: 393 });
    v.dispatchEvent(new Event("resize"));
    show(200);
    expect(height()).toBe("193px");
    stop();
  });

  it("marks a short space above the keyboard, and the keyboard moving (not a rotation while it stays up)", () => {
    vi.useFakeTimers();
    const { win, vv: v } = fakeWindow(852);
    const show = withShell(win, { height: 0, overlays: true });
    const stop = trackVisualViewport(win);
    show(336);
    expect(root.dataset.keyboard).toBe(""); // 516 left
    expect(root.dataset.keyboardMoving).toBe("");
    vi.advanceTimersByTime(KEYBOARD_MOVE_MS);
    expect(root.dataset.keyboardMoving).toBeUndefined();

    Object.assign(win, { innerHeight: 393 });
    Object.assign(v, { height: 393 });
    v.dispatchEvent(new Event("resize"));
    show(200);
    expect(root.dataset.keyboard).toBe("short"); // 193 left: bar and message box only
    expect(root.dataset.keyboardMoving).toBeUndefined();

    show(0);
    expect(root.dataset.keyboard).toBeUndefined();
    expect(root.dataset.keyboardMoving).toBe("");
    stop();
    expect(root.dataset.keyboardMoving).toBeUndefined();
    vi.useRealTimers();
  });

  it("does nothing where visualViewport is missing", () => {
    const stop = trackVisualViewport(Object.assign(new EventTarget(), { innerHeight: 800, visualViewport: null, document }) as unknown as Window);
    stop();
    expect(root.dataset.keyboard).toBeUndefined();
  });
});
