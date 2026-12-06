// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from "vitest";
import { HOST_DISPLAY_EVENT } from "./host";
import {
  applyViewportBox,
  DISMISS_DRAG_PX,
  dragDismissesKeyboard,
  installKeyboardDismiss,
  keyboardBox,
  KEYBOARD_MIN_PX,
  KEYBOARD_MOVE_MS,
  tapDismissesKeyboard,
  trackVisualViewport,
} from "./visualViewport";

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
  it("pins top to 0 for an overlay keyboard (iOS app) and follows offsetTop when non-overlay", () => {
    expect(keyboardBox(852, vv(852, 60), ios(336))).toEqual({ top: 0, height: 516 });
    expect(keyboardBox(852, vv(400, 60), ios(336))).toEqual({ top: 0, height: 400 });
    expect(keyboardBox(500, vv(440, 60), android(352))).toEqual({ top: 60, height: 440 });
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

describe("putting the keyboard away", () => {
  const html = (markup: string) => {
    const host = document.createElement("div");
    host.innerHTML = markup;
    return host;
  };

  it("a tap on plain chat content dismisses, a tap on something interactive or a moved finger does not", () => {
    const chat = html(`<p id="text">hi <a id="link" href="#">x</a></p><button><span id="inner">ok</span></button><div role="button" id="role">r</div><pre id="code">c</pre>`);
    const at = (id: string) => chat.querySelector(`#${id}`);
    expect(tapDismissesKeyboard(0, 0, at("text"), false)).toBe(true);
    expect(tapDismissesKeyboard(3, -4, at("code"), false)).toBe(true);
    expect(tapDismissesKeyboard(0, 0, chat, false)).toBe(true);
    for (const id of ["link", "inner", "role"]) expect(tapDismissesKeyboard(0, 0, at(id), false)).toBe(false);
    expect(tapDismissesKeyboard(0, 0, at("text"), true)).toBe(false);
    expect(tapDismissesKeyboard(0, 20, at("text"), false)).toBe(false);
  });

  it("only a drag down past the threshold dismisses; reading on upward or swiping sideways does not", () => {
    expect(dragDismissesKeyboard(0, DISMISS_DRAG_PX)).toBe(true);
    expect(dragDismissesKeyboard(10, DISMISS_DRAG_PX + 20)).toBe(true);
    expect(dragDismissesKeyboard(0, DISMISS_DRAG_PX - 1)).toBe(false);
    expect(dragDismissesKeyboard(0, -200)).toBe(false);
    expect(dragDismissesKeyboard(80, 40)).toBe(false);
  });

  describe("installKeyboardDismiss", () => {
    const touch = (el: Element, type: string, x: number, y: number) => {
      const point = { clientX: x, clientY: y, target: el };
      const e = new Event(type, { bubbles: true }) as Event & { touches: unknown[]; changedTouches: unknown[] };
      e.touches = type === "touchend" ? [] : [point];
      e.changedTouches = [point];
      el.dispatchEvent(e);
    };
    let stop = () => {};
    afterEach(() => {
      stop();
      document.body.innerHTML = "";
      delete document.documentElement.dataset.keyboard;
    });
    const setup = (keyboard: boolean) => {
      document.body.innerHTML = `<div id="chat"><p id="msg">hello</p><button id="btn">b</button></div><textarea id="box"></textarea>`;
      if (keyboard) document.documentElement.dataset.keyboard = "";
      else delete document.documentElement.dataset.keyboard;
      const box = document.getElementById("box") as HTMLTextAreaElement;
      box.focus();
      const chat = document.getElementById("chat") as HTMLElement;
      stop = installKeyboardDismiss(chat);
      return { box, chat, msg: document.getElementById("msg")!, btn: document.getElementById("btn")! };
    };

    it("blurs the message box on a tap on a message", () => {
      const { box, msg } = setup(true);
      touch(msg, "touchstart", 50, 50);
      touch(msg, "touchend", 51, 50);
      expect(document.activeElement).not.toBe(box);
    });
    it("blurs it once the finger has dragged down far enough", () => {
      const { box, msg } = setup(true);
      touch(msg, "touchstart", 50, 50);
      touch(msg, "touchmove", 50, 60);
      expect(document.activeElement).toBe(box);
      touch(msg, "touchmove", 52, 50 + DISMISS_DRAG_PX);
      expect(document.activeElement).not.toBe(box);
    });
    it("keeps it on a button tap, an upward scroll, and whenever the keyboard is not up", () => {
      const { box, msg, btn } = setup(true);
      touch(btn, "touchstart", 50, 50);
      touch(btn, "touchend", 50, 50);
      touch(msg, "touchstart", 50, 300);
      touch(msg, "touchmove", 50, 100);
      touch(msg, "touchend", 50, 100);
      expect(document.activeElement).toBe(box);
      stop();
      const again = setup(false);
      touch(again.msg, "touchstart", 50, 50);
      touch(again.msg, "touchend", 50, 50);
      expect(document.activeElement).toBe(again.box);
    });
  });
});
