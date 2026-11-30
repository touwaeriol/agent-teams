// @vitest-environment jsdom
// Prefetching (api/prefetch.ts): hover debounce (mouse only), one fetch per query, fresh data skipped, and the idle
// prefetch of the most recently active threads (capped, not while the page is hidden).
import { QueryClient, VueQueryPlugin } from "@tanstack/vue-query";
import { flushPromises, mount } from "@vue/test-utils";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { defineComponent, h } from "vue";
import { HOVER_MS, IDLE_THREADS, prefetchProject, prefetchThread, recentThreads, resetPrefetch, useHoverPrefetch, useIdlePrefetch, usePrefetchProjects } from "@/api/prefetch";
import { keys } from "@/api/queries";
import type { ThreadView } from "@/api/views";
import { DEFAULT_STALE_MS } from "@/lib/liveCache";

let calls: string[] = [];
function stubFetch() {
  calls = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (req: Request) => {
      const url = new URL(req.url, "http://x");
      calls.push(url.pathname);
      const body = url.pathname.endsWith("/messages") ? { items: [], next_cursor: null } : url.pathname.endsWith("/questions") || url.pathname.endsWith("/threads") ? [] : {};
      return new Response(JSON.stringify(body), { headers: { "content-type": "application/json" } });
    }),
  );
}
const newClient = () => new QueryClient({ defaultOptions: { queries: { staleTime: DEFAULT_STALE_MS, retry: false } } });

beforeEach(() => {
  resetPrefetch();
  stubFetch();
});
afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

const pointer = (pointerType: string) => ({ pointerType }) as PointerEvent;

describe("useHoverPrefetch", () => {
  it("runs once the mouse rested HOVER_MS, not when it left earlier, never for touch or pen", () => {
    vi.useFakeTimers();
    const run = vi.fn();
    const hover = useHoverPrefetch(run);
    hover.pointerenter(pointer("mouse"));
    vi.advanceTimersByTime(HOVER_MS - 1);
    hover.pointerleave();
    vi.advanceTimersByTime(HOVER_MS);
    expect(run).not.toHaveBeenCalled();
    for (const t of ["touch", "pen"]) hover.pointerenter(pointer(t));
    vi.advanceTimersByTime(HOVER_MS);
    expect(run).not.toHaveBeenCalled();
    hover.pointerenter(pointer("mouse"));
    hover.pointerenter(pointer("mouse")); // re-entering restarts the wait: still one run
    vi.advanceTimersByTime(HOVER_MS);
    expect(run).toHaveBeenCalledTimes(1);
  });
  it("runs at once when a finger or pen touches the row (they have no hover); a mouse press waits for its hover", () => {
    vi.useFakeTimers();
    const run = vi.fn();
    const hover = useHoverPrefetch(run);
    hover.pointerdown(pointer("mouse"));
    expect(run).not.toHaveBeenCalled();
    hover.pointerdown(pointer("touch"));
    hover.pointerdown(pointer("pen"));
    expect(run).toHaveBeenCalledTimes(2);
  });
});

describe("usePrefetchProjects", () => {
  it("prefetches the board of the card touched", async () => {
    const qc = newClient();
    let of!: ReturnType<typeof usePrefetchProjects>;
    const C = defineComponent({ setup: () => ((of = usePrefetchProjects()), () => h("div")) });
    mount(C, { global: { plugins: [[VueQueryPlugin, { queryClient: qc }]] as never[] } });
    of("p2").pointerdown(pointer("touch"));
    await flushPromises();
    expect(calls.sort()).toEqual(["/api/projects/p2/coordinator", "/api/projects/p2/threads"]);
  });
});

describe("prefetchThread / prefetchProject", () => {
  it("fetches what opening a thread loads, once per query", async () => {
    const qc = newClient();
    await prefetchThread(qc, "t1");
    await prefetchThread(qc, "t1");
    expect(calls.sort()).toEqual(["/api/conversations/t1/messages", "/api/conversations/t1/model", "/api/conversations/t1/questions", "/api/threads/t1"]);
    // The full view the detail shows (the list's row is trimmed): opening it after a hover shows no trimmed first frame.
    expect(qc.getQueryData(keys.thread("t1"))).toEqual({});
    expect(qc.getQueryData(keys.messages("t1"))).toEqual({ pages: [{ items: [], next_cursor: null }], pageParams: [undefined] });
  });
  it("skips queries that are fresh", async () => {
    const qc = newClient();
    qc.setQueryData(keys.thread("t2"), {});
    qc.setQueryData(keys.questions("t2"), []);
    qc.setQueryData(keys.conversationModel("t2"), {});
    qc.setQueryData(keys.messages("t2"), { pages: [{ items: [], next_cursor: null }], pageParams: [undefined] });
    qc.setQueryData(keys.threads("p1"), []);
    await prefetchThread(qc, "t2");
    await prefetchProject(qc, "p1");
    expect(calls).toEqual(["/api/projects/p1/coordinator"]);
  });
});

const thread = (id: string, at: string, status = "running") => ({ id, no: Number(id.slice(1)), status, last_activity_at: at, updated_at: at }) as unknown as ThreadView;
const list = Array.from({ length: 8 }, (_, i) => thread(`t${i + 1}`, `2026-11-${String(10 + i).padStart(2, "0")}T00:00:00Z`));
list.push(thread("t99", "2026-12-01T00:00:00Z", "archived"));

describe("recentThreads", () => {
  it("takes the k most recently active threads that are not archived", () => {
    expect(recentThreads(list, 3).map((t) => t.id)).toEqual(["t8", "t7", "t6"]);
  });
});

describe("useIdlePrefetch", () => {
  function mountIdle(threads: ThreadView[]) {
    const qc = newClient();
    let idle: (() => void) | undefined;
    vi.stubGlobal("requestIdleCallback", (fn: () => void) => ((idle = fn), 1));
    vi.stubGlobal("cancelIdleCallback", () => (idle = undefined));
    const C = defineComponent({ setup: () => (useIdlePrefetch(() => threads), () => h("div")) });
    mount(C, { global: { plugins: [[VueQueryPlugin, { queryClient: qc }]] as never[] } });
    return { runIdle: () => idle?.() };
  }
  it("prefetches what opening each of at most IDLE_THREADS threads loads when idle, one thread after another", async () => {
    const { runIdle } = mountIdle(list);
    expect(calls).toEqual([]);
    runIdle();
    await flushPromises();
    const opening = (id: string) => [`/api/threads/${id}`, `/api/conversations/${id}/messages`, `/api/conversations/${id}/questions`, `/api/conversations/${id}/model`];
    expect(calls).toEqual(recentThreads(list).flatMap((t) => opening(t.id)));
    expect(calls).toHaveLength(IDLE_THREADS * 4);
  });
  it("does nothing while the page is hidden or saving data", async () => {
    const hidden = vi.spyOn(document, "visibilityState", "get").mockReturnValue("hidden");
    mountIdle(list).runIdle();
    await flushPromises();
    expect(calls).toEqual([]);
    hidden.mockRestore();
    vi.stubGlobal("navigator", { ...navigator, connection: { saveData: true } });
    mountIdle(list).runIdle();
    await flushPromises();
    expect(calls).toEqual([]);
  });
});
