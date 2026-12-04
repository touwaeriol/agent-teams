// @vitest-environment jsdom
import { nextTick } from "vue";
import { describe, expect, it } from "vitest";
import { motionOf, prefersReducedMotion, readMotionChoice, trackMotion, useMotion } from "./motion";

describe("motion", () => {
  it("motionOf: the user's choice wins over the system", () => {
    expect(motionOf("system", true)).toBe("reduce");
    expect(motionOf("system", false)).toBe("full");
    expect(motionOf("full", true)).toBe("full");
    expect(motionOf("reduce", false)).toBe("reduce");
  });

  it("marks <html> from the system setting, then follows the choice and remembers it", async () => {
    localStorage.clear();
    let listener: ((e: { matches: boolean }) => void) | undefined;
    const win = Object.assign(Object.create(window), {
      document,
      matchMedia: () => ({ matches: true, addEventListener: (_: string, f: typeof listener) => (listener = f) }),
    }) as Window;
    trackMotion(win);
    expect(document.documentElement.dataset.motion).toBe("reduce");
    expect(prefersReducedMotion()).toBe(true);

    listener?.({ matches: false });
    await nextTick();
    expect(document.documentElement.dataset.motion).toBe("full");

    useMotion().setChoice("reduce");
    await nextTick();
    expect(document.documentElement.dataset.motion).toBe("reduce");
    expect(readMotionChoice()).toBe("reduce");
    useMotion().setChoice("system");
    expect(readMotionChoice()).toBe("system");
  });
});

describe("useReducedMotion", () => {
  it("is live and follows the user's choice", async () => {
    const { useReducedMotion, useMotion } = await import("./motion");
    const r = useReducedMotion();
    useMotion().setChoice("full");
    expect(r.value).toBe(false);
    useMotion().setChoice("reduce");
    expect(r.value).toBe(true);
  });
});
