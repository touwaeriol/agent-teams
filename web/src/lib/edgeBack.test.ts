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
  releaseGoesBack,
  scrolledSideways,
  SETTLE_MS,
  type BackButtonOptions,
  type BackState,
} from "./edgeBack";
import { pushOverlay } from "./overlay";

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
  it("closes our sheets and menus (lib/overlay.ts) from the top, then Element's popups by Escape", () => {
    const closed: string[] = [];
    const offs = [pushOverlay(() => closed.push("menu")), pushOverlay(() => closed.push("sheet"))];
    expect(layerOpen()).toBe(true);
    expect(closeLayer()).toBe(true);
    offs[1]();
    expect(closeLayer()).toBe(true);
    offs[0]();
    expect(closed).toEqual(["sheet", "menu"]);
    expect(layerOpen()).toBe(false);
    expect(closeLayer()).toBe(false);

    const overlay = document.createElement("div");
    overlay.className = "el-overlay";
    document.body.append(overlay);
    const keys = vi.fn((e: KeyboardEvent) => e.key === "Escape" && overlay.remove());
    document.addEventListener("keydown", keys);
    expect(layerOpen()).toBe(true);
    expect(closeLayer()).toBe(true);
    expect(keys).toHaveBeenCalledOnce();
    expect(layerOpen()).toBe(false);
    document.removeEventListener("keydown", keys);
  });

  it("ignores hidden overlays and reports a popup that will not close", () => {
    document.body.innerHTML = `<div class="el-overlay" style="display: none;"></div><div class="el-popper" aria-hidden="true"></div>`;
    expect(layerOpen()).toBe(false);
    document.body.innerHTML = `<div class="el-popper" aria-hidden="false"></div>`;
    expect(closeLayer()).toBe(false);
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
    let off = () => {};
    off = pushOverlay(() => off());
    expect(pressBack(o, -Infinity, 0, vi.fn())).toBe("layer");
    expect(layerOpen()).toBe(false);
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

  it("moves on when a popup will not close", () => {
    document.body.innerHTML = `<div class="el-popper" aria-hidden="false"></div>`;
    const o = options({ canGoBack: () => true });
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

  it("listens through agentTeamsHost.onBackButton (mobile/host.js) and exits through it", () => {
    let press = () => {};
    const unsubscribe = vi.fn();
    const host = { onBackButton: vi.fn((cb: () => void) => ((press = cb), unsubscribe)), exitApp: vi.fn() };
    const o = options();
    const stop = installBackButton({ agentTeamsHost: host } as unknown as Window, o);
    expect(host.onBackButton).toHaveBeenCalledOnce();
    press();
    press();
    expect(o.armExit).toHaveBeenCalledOnce();
    expect(host.exitApp).toHaveBeenCalledOnce();
    stop();
    expect(unsubscribe).toHaveBeenCalledOnce();
    // A browser or an older shell: nothing to subscribe to.
    expect(() => installBackButton(window, o)()).not.toThrow();
    expect(() => installBackButton({ agentTeamsHost: {} } as unknown as Window, o)()).not.toThrow();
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

  it("keeps the page offset until the previous page is on screen", async () => {
    vi.useFakeTimers();
    let arrived = () => {};
    const page = document.createElement("div");
    document.body.append(page);
    const stop = installEdgeSwipe(window, { page: () => page, canGoBack: () => true, goBack: () => new Promise<void>((r) => (arrived = r)), reducedMotion: () => false });
    touch("touchstart", 8);
    touch("touchmove", 300, 300, document.body, 300);
    touch("touchend", 300);
    await vi.advanceTimersByTimeAsync(SETTLE_MS + 50);
    expect(page.style.transform).not.toBe(""); // still slid out over the old route
    arrived();
    await vi.advanceTimersByTimeAsync(50);
    expect(page.style.transform).toBe("");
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
