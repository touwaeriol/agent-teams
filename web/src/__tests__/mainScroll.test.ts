// @vitest-environment jsdom
// lib/mainScroll: the shell's content column keeps its offset per history entry.
import { mount } from "@vue/test-utils";
import { afterEach, describe, expect, it, vi } from "vitest";
import { defineComponent, h, ref } from "vue";
import { START_LOCATION, type RouteLocationNormalized } from "vue-router";
import { createMainScroll } from "@/lib/mainScroll";

const at = (path: string, query: Record<string, string> = {}) => ({ path, query, hash: "" }) as unknown as RouteLocationNormalized;
const WINDOW = { left: 0, top: 0 };

/** A scroller whose offset is clamped to `max` (the content height), like a real element. */
function scroller(max = 10_000) {
  const el = document.createElement("div");
  const box = { top: 0, max };
  Object.defineProperty(el, "scrollTop", { get: () => box.top, set: (v: number) => (box.top = Math.min(Math.max(v, 0), box.max)) });
  return { el, box };
}

function setup(max?: number) {
  const state = { position: 0 };
  const s = createMainScroll(() => state);
  const { el, box } = scroller(max);
  mount(defineComponent({ setup: () => (s.useMainScroller(ref(el)), () => h("div")) }));
  s.behavior(at("/projects"), START_LOCATION, null);
  /** Navigate: remember (beforeEach), move the history entry, then scrollBehavior. */
  const go = (from: RouteLocationNormalized, to: RouteLocationNormalized, position: number, popstate = false) => {
    s.remember();
    state.position = position;
    return s.behavior(to, from, popstate ? WINDOW : null);
  };
  return { el, box, go };
}

afterEach(() => vi.useRealTimers());

describe("mainScroll", () => {
  it("restores the offset on back and starts a new page at the top", () => {
    const { el, go } = setup();
    el.scrollTop = 640;
    expect(go(at("/p/deliverables"), at("/p/deliverables/d1"), 1)).toEqual({ top: 0 });
    expect(el.scrollTop).toBe(0);
    el.scrollTop = 80;
    expect(go(at("/p/deliverables/d1"), at("/p/deliverables"), 0, true)).toEqual(WINDOW);
    expect(el.scrollTop).toBe(640);
    // Forward again: the page it left at 80.
    expect(go(at("/p/deliverables"), at("/p/deliverables/d1"), 1, true)).toEqual(WINDOW);
    expect(el.scrollTop).toBe(80);
  });

  it("leaves the offset alone when only the query changes", () => {
    const { el, go } = setup();
    el.scrollTop = 300;
    expect(go(at("/p"), at("/p", { panel: "library" }), 1)).toBe(false);
    expect(el.scrollTop).toBe(300);
    expect(go(at("/p", { panel: "library" }), at("/p"), 0, true)).toBe(false);
    expect(el.scrollTop).toBe(300);
  });

  it("an entry never seen before starts at the top, also on popstate", () => {
    const { el, go } = setup();
    el.scrollTop = 300;
    go(at("/a"), at("/b"), 5, true);
    expect(el.scrollTop).toBe(0);
  });

  it("keeps trying while the content is still too short, until the user scrolls", () => {
    const frames: FrameRequestCallback[] = [];
    vi.stubGlobal("requestAnimationFrame", (f: FrameRequestCallback) => frames.push(f));
    const { el, box, go } = setup();
    el.scrollTop = 900;
    go(at("/a"), at("/b"), 1);
    box.max = 100; // back on a page whose data is still loading
    go(at("/b"), at("/a"), 0, true);
    expect(el.scrollTop).toBe(100);
    box.max = 10_000;
    frames.shift()!(0);
    expect(el.scrollTop).toBe(900);
    expect(frames).toHaveLength(0);

    box.max = 100;
    go(at("/a"), at("/b"), 1);
    go(at("/b"), at("/a"), 0, true);
    el.scrollTop = 20; // the user scrolls: stop restoring
    box.max = 10_000;
    frames.shift()!(0);
    expect(el.scrollTop).toBe(20);
    vi.unstubAllGlobals();
  });
});
