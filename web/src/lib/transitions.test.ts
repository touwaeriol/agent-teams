// @vitest-environment jsdom
import { flushPromises } from "@vue/test-utils";
import { readdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { createMemoryHistory, createRouter, type Router } from "vue-router";
import { directionOf, expectBack, installPageTransitions, skipNextTransition, slideIn } from "./transitions";

const SRC = join(__dirname, "..");

describe("directionOf", () => {
  it.each([
    ["/projects", "/projects/p1", "push"],
    ["/projects/p1", "/projects/p1/threads/3", "push"],
    ["/me", "/settings/nodes", "push"],
    ["/projects/p1/threads/3", "/projects", "pop"],
    ["/settings/nodes", "/me", "pop"],
    ["/projects", "/inbox", null],
    ["/projects/p1", "/inbox", null],
    ["/inbox", "/projects/p1/threads/3", "push"],
    ["/projects/p1", "/projects/p2", null],
    ["/projects/p1", "/projects/p1", null],
  ])("%s → %s: %s", (from, to, dir) => expect(directionOf(from, to)).toBe(dir));

  it("a history move goes its own way", () => {
    expect(directionOf("/projects/p1", "/projects/p2", "back")).toBe("pop");
    expect(directionOf("/projects", "/inbox", "forward")).toBe("push");
  });
});

describe("slideIn", () => {
  afterEach(() => {
    delete document.documentElement.dataset.motion;
    delete document.documentElement.dataset.platform;
  });
  const el = () => Object.assign(document.createElement("div"), { animate: vi.fn() });

  it("slides the incoming page in from the side it comes from, a shorter way on Android", () => {
    const push = el();
    slideIn(push, "push");
    expect(push.animate.mock.calls[0][0][0]).toEqual({ transform: "translateX(30%)", opacity: 0 });
    const pop = el();
    document.documentElement.dataset.platform = "android";
    slideIn(pop, "pop");
    expect(pop.animate.mock.calls[0][0][0]).toEqual({ transform: "translateX(-15%)", opacity: 0 });
  });

  it("only fades with reduced motion", () => {
    document.documentElement.dataset.motion = "reduce";
    const e = el();
    slideIn(e, "push");
    expect(e.animate.mock.calls[0][0]).toEqual([{ opacity: 0 }, { opacity: 1 }]);
  });
});

describe("installPageTransitions", () => {
  let router: Router;
  let target: HTMLElement & { animate: ReturnType<typeof vi.fn> };
  let stop: () => void;
  const page = { render: () => null };
  const setup = async (opts: { enabled?: boolean; browserAnimatesHistory?: boolean } = {}) => {
    router = createRouter({ history: createMemoryHistory(), routes: [{ path: "/:p(.*)*", component: page }] });
    await router.push("/projects");
    target = Object.assign(document.createElement("div"), { animate: vi.fn() });
    stop = installPageTransitions(router, { target: () => target, enabled: () => opts.enabled ?? true, browserAnimatesHistory: opts.browserAnimatesHistory ?? false });
  };
  const doc = document as unknown as { startViewTransition?: unknown };
  beforeEach(() => delete doc.startViewTransition);
  afterEach(() => stop());

  it("without View Transitions the incoming page slides in on a push, nothing between tabs", async () => {
    await setup();
    await router.push("/projects/p1");
    await flushPromises();
    expect(target.animate).toHaveBeenCalledTimes(1);
    await router.push("/inbox");
    await flushPromises();
    expect(target.animate).toHaveBeenCalledTimes(1);
  });

  it("nothing while disabled (desktop, two columns) or after the edge swipe", async () => {
    await setup({ enabled: false });
    await router.push("/projects/p1");
    await flushPromises();
    stop();
    await setup();
    skipNextTransition();
    await router.push("/projects/p1");
    await flushPromises();
    expect(target.animate).not.toHaveBeenCalled();
    await router.push("/projects/p1/threads/2");
    await flushPromises();
    expect(target.animate).toHaveBeenCalledTimes(1);
  });

  it("leaves Safari's own swipe back alone but plays our back button's", async () => {
    await setup({ browserAnimatesHistory: true });
    await router.push("/projects/p1");
    await router.push("/projects/p1/threads/2");
    await flushPromises();
    target.animate.mockClear();
    router.back();
    await flushPromises();
    expect(router.currentRoute.value.path).toBe("/projects/p1");
    expect(target.animate).not.toHaveBeenCalled();
    expectBack();
    router.back();
    await flushPromises();
    expect(router.currentRoute.value.path).toBe("/projects");
    expect(target.animate).toHaveBeenCalledTimes(1);
  });

  it("leaves Safari's own swipe forward alone too", async () => {
    await setup({ browserAnimatesHistory: true });
    await router.push("/projects/p1");
    router.back();
    await flushPromises();
    target.animate.mockClear();
    router.forward();
    await flushPromises();
    expect(router.currentRoute.value.path).toBe("/projects/p1");
    expect(target.animate).not.toHaveBeenCalled();
  });

  it("an update callback the browser calls after the snapshot wait has timed out finishes at once", async () => {
    vi.useFakeTimers();
    let update!: () => Promise<void>;
    doc.startViewTransition = vi.fn((u: () => Promise<void>) => ((update = u), { finished: new Promise<void>(() => {}) }));
    await setup();
    const moved = router.push("/projects/p1");
    await vi.advanceTimersByTimeAsync(600);
    await moved;
    await vi.runAllTimersAsync();
    vi.useRealTimers();
    expect(router.currentRoute.value.path).toBe("/projects/p1");
    const late = await Promise.race([update().then(() => "done"), new Promise((r) => setTimeout(() => r("frozen"), 50))]);
    expect(late).toBe("done");
  });

  it("a cancelled move's afterEach does not end the move that replaced it", async () => {
    const updates: (() => Promise<void>)[] = [];
    doc.startViewTransition = vi.fn((u: () => Promise<void>) => (updates.push(u), { finished: new Promise<void>(() => {}) }));
    await setup();
    const first = router.push("/projects/p1");
    await flushPromises();
    const second = router.push("/projects/p1/threads/2");
    await flushPromises();
    expect(updates).toHaveLength(2);
    void updates[0]();
    await first;
    await flushPromises();
    expect(router.currentRoute.value.path).toBe("/projects");
    // The second transition still waits for its own page: its snapshot lets the move go on at once.
    void updates[1]();
    await flushPromises();
    expect(router.currentRoute.value.path).toBe("/projects/p1/threads/2");
    await second;
  });

  it("an earlier transition ending leaves the next one's mark and name alone", async () => {
    const ends: (() => void)[] = [];
    doc.startViewTransition = vi.fn((update: () => Promise<void>) => {
      const updated = update();
      return { finished: updated.then(() => new Promise<void>((r) => ends.push(r))) };
    });
    await setup();
    await router.push("/projects/p1");
    await flushPromises();
    await router.push("/projects/p1/threads/2");
    await flushPromises();
    ends[0]();
    await flushPromises();
    expect(document.documentElement.dataset.nav).toBe("push");
    expect(target.style.getPropertyValue("view-transition-name")).toBe("at-page");
    ends[1]();
    await flushPromises();
    expect(document.documentElement.dataset.nav).toBeUndefined();
    expect(target.style.getPropertyValue("view-transition-name")).toBe("");
  });

  it("with View Transitions it marks the direction and names the page until the transition ends", async () => {
    let finish!: () => void;
    const seen: (string | undefined)[] = [];
    doc.startViewTransition = vi.fn((update: () => Promise<void>) => {
      seen.push(document.documentElement.dataset.nav, target.style.getPropertyValue("view-transition-name"));
      const updated = update();
      return { finished: updated.then(() => new Promise<void>((r) => (finish = r))) };
    });
    await setup();
    await router.push("/projects/p1");
    await flushPromises();
    expect(router.currentRoute.value.path).toBe("/projects/p1");
    expect(seen).toEqual(["push", "at-page"]);
    expect(target.animate).not.toHaveBeenCalled();
    finish();
    await flushPromises();
    expect(document.documentElement.dataset.nav).toBeUndefined();
    expect(target.style.getPropertyValue("view-transition-name")).toBe("");
  });
});

describe("motion tokens", () => {
  // CSS through vitest's ?raw comes back empty: read the files themselves.
  const files = readdirSync(SRC, { recursive: true, encoding: "utf8" }).filter((f) => /\.(vue|css|ts)$/.test(f) && !f.includes("node_modules"));
  const read = (f: string) => readFileSync(join(SRC, f), "utf8");
  const base = read("styles/base.css");

  it("every --motion-* / --ease-* in use is defined in base.css", () => {
    const used = new Set(files.flatMap((f) => [...read(f).matchAll(/var\((--(?:motion|ease)-[a-z-]+)\)|getPropertyValue\("(--(?:motion|ease)-[a-z-]+)"\)/g)].map((m) => m[1] ?? m[2])));
    expect(used.size).toBeGreaterThan(5);
    expect([...used].filter((v) => !base.includes(`${v}:`))).toEqual([]);
  });
});
