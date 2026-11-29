// @vitest-environment jsdom
// frameBatched: deferred calls wait for one animation frame; other calls run the waiting ones first (order kept).
import { afterEach, describe, expect, it, vi } from "vitest";
import { frameBatched } from "@/lib/frameBatch";

function frames() {
  const cbs: FrameRequestCallback[] = [];
  vi.stubGlobal("requestAnimationFrame", (cb: FrameRequestCallback) => cbs.push(cb));
  vi.stubGlobal("cancelAnimationFrame", (id: number) => (cbs[id - 1] = () => {}));
  return { tick: () => cbs.splice(0).forEach((cb) => cb(0)), pending: () => cbs.length };
}

afterEach(() => vi.unstubAllGlobals());

describe("frameBatched", () => {
  it("runs a burst of deferred calls in one frame, in order", () => {
    const f = frames();
    const log: string[] = [];
    const b = frameBatched((t: string, n: number) => log.push(`${t}${n}`), new Set(["s"]));
    b.push("s", 1);
    b.push("s", 2);
    expect(log).toEqual([]);
    expect(f.pending()).toBe(1);
    f.tick();
    expect(log).toEqual(["s1", "s2"]);
  });
  it("runs waiting calls before any other call", () => {
    const f = frames();
    const log: string[] = [];
    const b = frameBatched((t: string, n: number) => log.push(`${t}${n}`), new Set(["s"]));
    b.push("s", 1);
    b.push("m", 2);
    expect(log).toEqual(["s1", "m2"]);
    f.tick();
    b.flush();
    expect(log).toEqual(["s1", "m2"]);
  });
  it("runs at once in a hidden tab", () => {
    frames();
    vi.spyOn(document, "visibilityState", "get").mockReturnValue("hidden");
    const log: number[] = [];
    frameBatched((_t: string, n: number) => log.push(n), new Set(["s"])).push("s", 1);
    expect(log).toEqual([1]);
  });
});
