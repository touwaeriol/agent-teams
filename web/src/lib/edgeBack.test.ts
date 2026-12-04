// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from "vitest";
import {
  backStep,
  closeLayer,
  edgeStart,
  installBackButton,
  installEdgeSwipe,
  intentOf,
  layerOpen,
  ownsEdgeSwipe,
  pressBack,
  pushLayer,
  releaseGoesBack,
  scrolledSideways,
  SETTLE_MS,
  type BackButtonOptions,
  type BackState,
} from "./edgeBack";

afterEach(() => {
  document.body.innerHTML = "";
  document.documentElement.removeAttribute("data-keyboard");
  vi.useRealTimers();
});

/** A horizontally scrollable box (a code block, a table) scrolled to `left`. */
function scroller(left: number) {
  const box = document.createElement("pre");
  const inner = document.createElement("code");
  box.append(inner);
  document.body.append(box);
  Object.defineProperties(box, { scrollWidth: { value: 900 }, clientWidth: { value: 300 }, scrollLeft: { value: left, writable: true } });
  return inner;
}

describe("who draws the edge swipe", () => {
  it.each([
    [{ platform: "ios", shell: "app" }, true],
    [{ platform: "ios", shell: "pwa" }, true],
    [{ platform: "ios", shell: "browser" }, false], // Safari's own edge swipe
    [{ platform: "android", shell: "app" }, false], // the system back gesture
    [{ platform: "desktop", shell: "browser" }, false],
  ] as const)("%o → %s", (info, owns) => expect(ownsEdgeSwipe(info)).toBe(owns));
});

describe("edgeStart", () => {
  it("only within 20px of the left edge, past the safe area", () => {
    expect(edgeStart(0, null)).toBe(true);
    expect(edgeStart(20, null)).toBe(true);
    expect(edgeStart(21, null)).toBe(false);
    expect(edgeStart(60, null, 47)).toBe(true); // landscape notch on the left
    expect(edgeStart(68, null, 47)).toBe(false);
  });

  it("leaves a code block or table that is scrolled sideways to scroll back", () => {
    expect(scrolledSideways(scroller(40))).toBe(true);
    expect(edgeStart(5, scroller(40))).toBe(false);
    // At its start a swipe right cannot scroll it, so it goes back.
    expect(edgeStart(5, scroller(0))).toBe(true);
  });

  it("not on sliders or elements that opt out", () => {
    const range = Object.assign(document.createElement("input"), { type: "range" });
    const own = document.createElement("div");
    own.dataset.noEdgeBack = "";
    own.append(document.createElement("span"));
    document.body.append(range, own);
    expect(edgeStart(5, range)).toBe(false);
    expect(edgeStart(5, own.firstElementChild)).toBe(false);
  });
});

describe("intentOf and releaseGoesBack", () => {
  it("waits for 10px, then takes only a mostly-rightward move", () => {
    expect(intentOf(6, 3)).toBe("pending");
    expect(intentOf(14, 4)).toBe("swipe");
    expect(intentOf(12, 14)).toBe("cancel"); // vertical scroll
    expect(intentOf(-14, 0)).toBe("cancel"); // swiping a row left
  });

  it("goes back past a third of the width or on a fling", () => {
    expect(releaseGoesBack(131, 390, 0)).toBe(true);
    expect(releaseGoesBack(129, 390, 0)).toBe(false);
    expect(releaseGoesBack(40, 390, 0.5)).toBe(true);
    expect(releaseGoesBack(40, 390, 0.3)).toBe(false);
  });
});

describe("backStep (design §5 order)", () => {
  const base: BackState = { layer: false, keyboard: false, canGoBack: false, home: true, armed: false };
  it.each([
    [{ layer: true, keyboard: true, canGoBack: true }, "layer"],
    [{ keyboard: true, canGoBack: true }, "keyboard"],
    [{ canGoBack: true, home: false }, "page"],
    [{ home: false }, "home"],
    [{}, "arm-exit"],
    [{ armed: true }, "exit"],
  ] as [Partial<BackState>, string][])("%o → %s", (s, step) => expect(backStep({ ...base, ...s })).toBe(step));
});

describe("layers", () => {
  it("closes registered layers last-in first-out, then Element's popups by Escape", () => {
    const closed: string[] = [];
    const a = pushLayer(() => closed.push("menu"));
    pushLayer(() => closed.push("sheet"));
    expect(layerOpen()).toBe(true);
    closeLayer();
    closeLayer();
    expect(closed).toEqual(["sheet", "menu"]);
    a();
    expect(layerOpen()).toBe(false);

    const overlay = document.createElement("div");
    overlay.className = "el-overlay";
    document.body.append(overlay);
    const keys = vi.fn((e: KeyboardEvent) => e.key === "Escape" && overlay.remove());
    document.addEventListener("keydown", keys);
    expect(layerOpen()).toBe(true);
    closeLayer();
    expect(keys).toHaveBeenCalledOnce();
    expect(layerOpen()).toBe(false);
    document.removeEventListener("keydown", keys);
  });

  it("ignores hidden overlays", () => {
    document.body.innerHTML = `<div class="el-overlay" style="display: none;"></div><div class="el-popper" aria-hidden="true"></div>`;
    expect(layerOpen()).toBe(false);
  });
});

describe("pressBack (Android)", () => {
  const options = (o: Partial<BackButtonOptions> = {}): BackButtonOptions => ({
    canGoBack: () => false,
    goBack: vi.fn(),
    home: () => true,
    goHome: vi.fn(),
    armExit: vi.fn(),
    ...o,
  });

  it("closes a menu, then the keyboard, then goes back a page", () => {
    const o = options({ canGoBack: () => true });
    const unregister = pushLayer(vi.fn());
    expect(pressBack(o, -Infinity, 0, vi.fn())).toBe("layer");
    unregister();
    const input = document.createElement("input");
    document.body.append(input);
    input.focus();
    document.documentElement.setAttribute("data-keyboard", "");
    expect(pressBack(o, -Infinity, 0, vi.fn())).toBe("keyboard");
    expect(document.activeElement).not.toBe(input);
    document.documentElement.removeAttribute("data-keyboard");
    expect(pressBack(o, -Infinity, 0, vi.fn())).toBe("page");
    expect(o.goBack).toHaveBeenCalledOnce();
  });

  it("returns to 项目 from another tab, then exits on a second press within 2s", () => {
    const exit = vi.fn();
    expect(pressBack(options({ home: () => false }), -Infinity, 0, exit)).toBe("home");
    const o = options();
    expect(pressBack(o, -Infinity, 1000, exit)).toBe("arm-exit");
    expect(o.armExit).toHaveBeenCalledOnce();
    expect(pressBack(o, 1000, 2500, exit)).toBe("exit");
    expect(exit).toHaveBeenCalledOnce();
    expect(pressBack(o, 1000, 3500, exit)).toBe("arm-exit"); // too late: armed again
  });

  it("listens to @capacitor/app's backButton only in the Android app", async () => {
    const listeners: (() => void)[] = [];
    const remove = vi.fn(async () => {});
    const App = { addListener: vi.fn((_e: string, cb: () => void) => (listeners.push(cb), Promise.resolve({ remove }))), exitApp: vi.fn(async () => {}) };
    const win = { Capacitor: { getPlatform: () => "android", Plugins: { App } } } as unknown as Window;
    const o = options();
    const stop = installBackButton(win, o);
    expect(App.addListener).toHaveBeenCalledWith("backButton", expect.any(Function));
    listeners[0]();
    listeners[0]();
    expect(o.armExit).toHaveBeenCalledOnce();
    expect(App.exitApp).toHaveBeenCalledOnce();
    stop();
    await Promise.resolve();
    await Promise.resolve();
    expect(remove).toHaveBeenCalled();

    const ios = { Capacitor: { getPlatform: () => "ios", Plugins: { App } } } as unknown as Window;
    App.addListener.mockClear();
    installBackButton(ios, o)();
    installBackButton(window, o)();
    expect(App.addListener).not.toHaveBeenCalled();
  });
});

describe("installEdgeSwipe", () => {
  const touch = (type: string, x: number, y = 300, target: EventTarget = document.body, t = 0) => {
    const e = new Event(type, { bubbles: true, cancelable: true }) as Event & { touches: { clientX: number; clientY: number }[] };
    Object.defineProperty(e, "touches", { value: type === "touchend" ? [] : [{ clientX: x, clientY: y }] });
    Object.defineProperty(e, "timeStamp", { value: t });
    target.dispatchEvent(e);
    return e;
  };

  function setup(reduced = false, canGoBack = true) {
    const page = document.createElement("div");
    document.body.append(page);
    const goBack = vi.fn();
    const stop = installEdgeSwipe(window, { page: () => page, canGoBack: () => canGoBack, goBack, reducedMotion: () => reduced });
    return { page, goBack, stop };
  }

  it("drags the page with the finger and goes back after the closing slide", () => {
    vi.useFakeTimers();
    const { page, goBack, stop } = setup();
    touch("touchstart", 8);
    const move = touch("touchmove", 60, 302, document.body, 16);
    expect(move.defaultPrevented).toBe(true);
    expect(page.style.transform).toBe("translate3d(52px,0,0)");
    touch("touchmove", 300, 302, document.body, 300);
    touch("touchend", 300);
    expect(page.style.transition).toContain(`${SETTLE_MS}ms`);
    expect(goBack).not.toHaveBeenCalled();
    vi.advanceTimersByTime(SETTLE_MS);
    expect(goBack).toHaveBeenCalledOnce();
    stop();
  });

  it("springs back when let go early", () => {
    vi.useFakeTimers();
    const { page, goBack, stop } = setup();
    touch("touchstart", 8);
    touch("touchmove", 40, 300, document.body, 16);
    touch("touchmove", 60, 300, document.body, 400);
    touch("touchend", 60);
    vi.advanceTimersByTime(SETTLE_MS);
    expect(goBack).not.toHaveBeenCalled();
    expect(page.style.transform).toBe("");
    stop();
  });

  it("with reduced motion still follows the finger, then switches without the closing slide", () => {
    const { page, goBack, stop } = setup(true);
    touch("touchstart", 8);
    touch("touchmove", 300, 300, document.body, 300);
    expect(page.style.transform).toBe("translate3d(292px,0,0)");
    touch("touchend", 300);
    expect(goBack).toHaveBeenCalledOnce();
    expect(page.style.transform).toBe("");
    stop();
  });

  it("leaves vertical scrolls, touches away from the edge, scrolled code blocks and first pages alone", () => {
    const { page, goBack, stop } = setup();
    touch("touchstart", 8);
    expect(touch("touchmove", 12, 340).defaultPrevented).toBe(false);
    touch("touchstart", 80);
    expect(touch("touchmove", 200, 300).defaultPrevented).toBe(false);
    const code = scroller(30);
    touch("touchstart", 8, 300, code);
    expect(touch("touchmove", 200, 300, code).defaultPrevented).toBe(false);
    touch("touchend", 200);
    expect(page.style.transform).toBe("");
    expect(goBack).not.toHaveBeenCalled();
    stop();

    const root = setup(false, false);
    touch("touchstart", 8);
    expect(touch("touchmove", 200, 300).defaultPrevented).toBe(false);
    root.stop();
  });
});
