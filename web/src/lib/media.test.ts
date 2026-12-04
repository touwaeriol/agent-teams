// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from "vitest";
import { effectScope } from "vue";
import { trackPane } from "./layout";
import { useIsWide } from "./media";

type Seg = { x: number; y: number; width: number; height: number };
function windowOf(width: number, segments: Seg[] | null = null) {
  Object.defineProperty(window, "innerWidth", { configurable: true, value: width });
  Object.assign(window, { innerHeight: 800, viewport: { segments } });
  vi.stubGlobal("matchMedia", (q: string) => ({ matches: Number(/min-width:\s*(\d+)px/.exec(q)?.[1] ?? Infinity) <= width, addEventListener() {}, removeEventListener() {} }));
  trackPane(window);
  window.dispatchEvent(new Event("resize"));
}
const wide = () => {
  const scope = effectScope();
  const value = scope.run(() => useIsWide().value);
  scope.stop();
  return value;
};

afterEach(() => {
  windowOf(1024);
  vi.unstubAllGlobals();
});

describe("useIsWide (the desktop layout)", () => {
  it("follows the 1024 breakpoint without a hinge", () => {
    windowOf(1023);
    expect(wide()).toBe(false);
    windowOf(1024);
    expect(wide()).toBe(true);
    windowOf(1440);
    expect(wide()).toBe(true);
  });
  it("is never wide across a hinge, whatever the width", () => {
    windowOf(1114, [{ x: 0, y: 0, width: 540, height: 720 }, { x: 574, y: 0, width: 540, height: 720 }]);
    expect(wide()).toBe(false);
    windowOf(1104, [{ x: 0, y: 0, width: 1104, height: 426 }, { x: 0, y: 458, width: 1104, height: 426 }]);
    expect(wide()).toBe(false);
  });
});
