// @vitest-environment jsdom
// #75 F2/F4: the project stream keeps the cache fresh (resume by last event id, reset), what counts
// as fresh (fetch time apart from patches, coverage across resumes, events during a fetch), events
// patched in place instead of refetching, and deliverable lookups merged into one request.
import { QueryClient, useQuery, VueQueryPlugin } from "@tanstack/vue-query";
import { flushPromises, mount } from "@vue/test-utils";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { defineComponent, h, ref } from "vue";
import { applyProjectEvent, STORAGE_REFRESH_MS, WAITING_REFRESH_MS } from "@/api/events";
import { keys, useConversationModel, useDeliverablesByIds, useThreads } from "@/api/queries";
import { useProjectEvents } from "@/api/sse";
import type { DeliverableView, ThreadView } from "@/api/views";
import { batchById } from "@/lib/batch";
import {
  DEFAULT_STALE_MS,
  holdStream,
  LIVE_MAX_MS,
  liveStaleTime,
  liveWrite,
  resetStreams,
  streamCursor,
  streamOpened,
  streamReset,
  trackFetches,
} from "@/lib/liveCache";
import { thread } from "./fixtures";

class FakeSource {
  static all: FakeSource[] = [];
  readyState = 0;
  onopen: (() => void) | null = null;
  onerror: (() => void) | null = null;
  listeners = new Map<string, (e: MessageEvent) => void>();
  closed = false;
  constructor(public url: string) {
    FakeSource.all.push(this);
  }
  addEventListener(name: string, fn: (e: MessageEvent) => void) {
    this.listeners.set(name, fn);
  }
  close() {
    this.closed = true;
  }
  emit(name: string, data: string, id = "") {
    this.listeners.get(name)?.({ data, lastEventId: id } as MessageEvent);
  }
}

function deferred<T>() {
  let resolve!: (v: T) => void;
  const promise = new Promise<T>((r) => (resolve = r));
  return { promise, resolve };
}

function client(now = () => Date.now()) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: DEFAULT_STALE_MS } } });
  trackFetches(qc, now);
  return qc;
}

const threadsQuery = (qc: QueryClient, pid = "p1") => qc.getQueryCache().find({ queryKey: keys.threads(pid), exact: true })!;

beforeEach(() => {
  resetStreams();
  FakeSource.all = [];
  vi.stubGlobal("EventSource", FakeSource);
});
afterEach(() => {
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  vi.useRealTimers();
});

describe("project stream: resume and reset", () => {
  function mountStream(qc: QueryClient, pid = ref("p1")) {
    const C = defineComponent({
      setup() {
        useProjectEvents(pid);
        return () => h("div");
      },
    });
    const w = mount(C, { global: { plugins: [[VueQueryPlugin, { queryClient: qc }]] as never[] } });
    return { w, pid };
  }

  it("switching away and back resumes from the project's last event id (pings count) and keeps the coverage", async () => {
    const qc = client();
    const spy = vi.spyOn(qc, "invalidateQueries");
    const { pid, w } = mountStream(qc);
    const first = FakeSource.all[0];
    expect(first.url).toBe("/api/projects/p1/events");
    first.onopen?.();
    first.emit("ping", "{}", "5");
    first.emit("thread", "{}", "6");
    expect(streamCursor("p1")).toBe("6");
    pid.value = "p2";
    await flushPromises();
    expect(first.closed).toBe(true);
    expect(FakeSource.all[1].url).toBe("/api/projects/p2/events");
    pid.value = "p1";
    await flushPromises();
    const back = FakeSource.all[2];
    expect(back.url).toBe("/api/projects/p1/events?last_event_id=6");
    back.onopen?.();
    expect(spy).not.toHaveBeenCalledWith({ queryKey: keys.projectScope("p1") });
    w.unmount();
  });

  it("a reset frame, or a fresh start after coverage was lost, refetches the project once", async () => {
    const qc = client();
    const spy = vi.spyOn(qc, "invalidateQueries");
    mountStream(qc);
    const src = FakeSource.all[0];
    src.onopen?.(); // first start: nothing was covered, nothing to refetch
    expect(spy).not.toHaveBeenCalled();
    src.emit("reset", "{}", "90");
    expect(spy).toHaveBeenCalledWith({ queryKey: keys.projectScope("p1") });
    spy.mockClear();
    // covered before, but nothing to resume from (no id was seen): events may be missing
    resetStreams();
    streamOpened("p1", false);
    mountStream(qc);
    const again = FakeSource.all[1];
    expect(again.url).toBe("/api/projects/p1/events");
    again.onopen?.();
    expect(spy).toHaveBeenCalledWith({ queryKey: keys.projectScope("p1") });
  });
});

describe("the first screen before the stream opened (#81)", () => {
  // The board's list is fetched before the project stream connects: its snapshot may miss events up to the subscription.
  function mountBoard(qc: QueryClient, gate?: Promise<void>, use: () => unknown = () => useThreads("p1")) {
    let fetches = 0;
    const C = defineComponent({
      setup() {
        use();
        useProjectEvents("p1");
        return () => h("div");
      },
    });
    vi.stubGlobal(
      "fetch",
      vi.fn(async () => {
        fetches++;
        if (fetches === 1 && gate) await gate;
        return new Response(JSON.stringify([thread(1)]), { headers: { "content-type": "application/json" } });
      }),
    );
    mount(C, { global: { plugins: [[VueQueryPlugin, { queryClient: qc }]] as never[] } });
    return { count: () => fetches };
  }
  const later = () => new Promise((r) => setTimeout(r, 5));

  it("a query fetched before the first open is refetched once, quietly, and the stream covers it from then on", async () => {
    const qc = client();
    const board = mountBoard(qc);
    await flushPromises();
    expect(board.count()).toBe(1);
    expect(liveStaleTime(threadsQuery(qc))).toBe(DEFAULT_STALE_MS); // fetched before the stream: not covered
    await later();
    FakeSource.all[0].onopen?.();
    await flushPromises();
    expect(board.count()).toBe(2);
    expect(threadsQuery(qc).state.status).toBe("success"); // the list stayed shown
    expect(liveStaleTime(threadsQuery(qc))).toBeGreaterThan(60_000);
    FakeSource.all[0].emit("ping", "{}", "5");
    FakeSource.all[0].onopen?.(); // the browser reconnecting by itself (resumes from 5): no more refetches
    await flushPromises();
    expect(board.count()).toBe(2);
  });

  it("a query the stream does not keep (not liveStaleTime) is not refetched", async () => {
    const qc = client();
    qc.setQueryData(keys.threads("p1"), [thread(1)]); // t1 belongs to p1
    const board = mountBoard(qc, undefined, () => useConversationModel("t1"));
    await flushPromises();
    await later();
    FakeSource.all[0].onopen?.();
    await flushPromises();
    expect(board.count()).toBe(1);
  });

  it("a refetch whose thread left the cache (deleted) keeps its project: no refetch loop", async () => {
    const qc = client();
    qc.setQueryData(keys.threads("p1"), [thread(1)]);
    let fetches = 0;
    const C = defineComponent({
      setup() {
        useQuery({ queryKey: keys.tasks("t1"), queryFn: async () => (fetches++, await later(), []), staleTime: liveStaleTime });
        useProjectEvents("p1");
        return () => h("div");
      },
    });
    mount(C, { global: { plugins: [[VueQueryPlugin, { queryClient: qc }]] as never[] } });
    await later();
    await flushPromises();
    expect(fetches).toBe(1);
    qc.setQueryData(keys.threads("p1"), []); // the thread was deleted: nothing names its project any more
    await later();
    FakeSource.all[0].onopen?.();
    for (let i = 0; i < 5; i++) await later();
    await flushPromises();
    expect(fetches).toBe(2); // the catch-up, once
  });

  it("a fetch started before the open and answered after it is refetched once it lands", async () => {
    const qc = client();
    let release!: () => void;
    const board = mountBoard(qc, new Promise<void>((r) => (release = r)));
    await flushPromises();
    await later();
    FakeSource.all[0].onopen?.();
    await flushPromises();
    expect(board.count()).toBe(1); // still in flight: nothing to refetch yet
    release();
    await flushPromises();
    await flushPromises();
    expect(board.count()).toBe(2);
    expect(liveStaleTime(threadsQuery(qc))).toBeGreaterThan(60_000);
  });
});

describe("freshness (liveStaleTime)", () => {
  // Only the clock is fake: dataUpdatedAt (vue-query) and the fetch times read the same Date.now.
  const at = (ms: number) => vi.setSystemTime(ms);
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ["Date"] });
    at(1000);
  });

  it("fetched after the stream covered the project: fresh until LIVE_MAX_MS; not covered or not held: the default", async () => {
    at(1000);
    const qc = client();
    const release = holdStream("p1");
    streamOpened("p1", false, 500);
    await qc.fetchQuery({ queryKey: keys.threads("p1"), queryFn: async () => [thread(1)] });
    const q = threadsQuery(qc);
    expect(liveStaleTime(q, 2000)).toBeGreaterThan(60_000);
    expect(q.isStaleByTime(liveStaleTime(q))).toBe(false);
    expect(liveStaleTime(q, 1000 + LIVE_MAX_MS)).toBe(DEFAULT_STALE_MS);
    release();
    expect(liveStaleTime(q, 2000)).toBe(DEFAULT_STALE_MS);
  });

  it("a hold released after resetStreams (logout, another user) leaves the next hold's coverage intact", async () => {
    const qc = client();
    const old = holdStream("p1");
    resetStreams();
    old(); // the page unmounts after the cache was dropped
    const release = holdStream("p1");
    streamOpened("p1", false, 500);
    await qc.fetchQuery({ queryKey: keys.threads("p1"), queryFn: async () => [thread(1)] });
    expect(liveStaleTime(threadsQuery(qc), 2000)).toBeGreaterThan(60_000);
    release();
    expect(liveStaleTime(threadsQuery(qc), 2000)).toBe(DEFAULT_STALE_MS);
  });

  it("(a) an old copy patched by an event stays stale: the fetch time is not dataUpdatedAt", async () => {
    at(100);
    const qc = client();
    holdStream("p1");
    await qc.fetchQuery({ queryKey: keys.threads("p1"), queryFn: async () => [thread(1)] }); // before coverage
    at(1000);
    streamOpened("p1", false, 1000);
    applyProjectEvent(qc, "p1", "thread", { thread: thread(2) });
    const q = threadsQuery(qc);
    expect(q.state.data).toHaveLength(2);
    expect(liveStaleTime(q, 1001)).toBe(DEFAULT_STALE_MS);
    at(1000 + DEFAULT_STALE_MS + 1);
    applyProjectEvent(qc, "p1", "thread", { thread: thread(2, { title: "again" }) }); // patched again, still stale
    expect(q.state.dataUpdatedAt).toBe(Date.now());
    at(Date.now() + DEFAULT_STALE_MS + 1);
    expect(q.isStaleByTime(liveStaleTime(q))).toBe(true);
    // refetched: fresh
    await qc.fetchQuery({ queryKey: keys.threads("p1"), queryFn: async () => [thread(2), thread(1)], staleTime: 0 });
    expect(q.isStaleByTime(liveStaleTime(q))).toBe(false);
  });

  it("(b) a resumed stream keeps the coverage start; a reset or a start without an id moves it", async () => {
    at(1000);
    const qc = client();
    holdStream("p1");
    streamOpened("p1", false, 500);
    await qc.fetchQuery({ queryKey: keys.threads("p1"), queryFn: async () => [thread(1)] });
    const q = threadsQuery(qc);
    expect(streamOpened("p1", true, 5000)).toBe(false); // resumed: the replay fills the gap
    expect(liveStaleTime(q, 5001)).toBeGreaterThan(DEFAULT_STALE_MS);
    streamReset("p1", 6000);
    expect(liveStaleTime(q, 6001)).toBe(DEFAULT_STALE_MS);
    at(7000);
    await qc.fetchQuery({ queryKey: keys.threads("p1"), queryFn: async () => [thread(1)], staleTime: 0 });
    expect(liveStaleTime(q, 7001)).toBeGreaterThan(DEFAULT_STALE_MS);
    expect(streamOpened("p1", false, 8000)).toBe(true); // a fresh start after coverage: events were lost
    expect(liveStaleTime(q, 8001)).toBe(DEFAULT_STALE_MS);
  });

  it("(c) an event that arrives while its query is fetching is applied again on the (older) result", async () => {
    const qc = client();
    // first fetch: no data to patch yet
    const first = deferred<ThreadView[]>();
    const p1 = qc.fetchQuery({ queryKey: keys.threads("p1"), queryFn: () => first.promise });
    applyProjectEvent(qc, "p1", "thread", { thread: thread(3) });
    first.resolve([thread(2), thread(1)]);
    await p1;
    expect(qc.getQueryData<ThreadView[]>(keys.threads("p1"))!.map((x) => x.no)).toEqual([3, 2, 1]);
    // a refetch whose snapshot was taken before the event
    const second = deferred<ThreadView[]>();
    const p2 = qc.fetchQuery({ queryKey: keys.threads("p1"), queryFn: () => second.promise, staleTime: 0 });
    applyProjectEvent(qc, "p1", "thread", { thread: thread(2, { title: "renamed" }) });
    second.resolve([thread(3), thread(2), thread(1)]);
    await p2;
    expect(qc.getQueryData<ThreadView[]>(keys.threads("p1"))!.find((x) => x.no === 2)?.title).toBe("renamed");
    // a write with nothing in flight is not replayed later
    liveWrite<ThreadView[]>(qc, keys.threads("p1"), (l) => l?.filter((x) => x.no !== 1));
    await qc.fetchQuery({ queryKey: keys.threads("p1"), queryFn: async () => [thread(1)], staleTime: 0 });
    expect(qc.getQueryData<ThreadView[]>(keys.threads("p1"))!.map((x) => x.no)).toEqual([1]);
  });

  it("thread and conversation keys belong to the project whose list holds them", async () => {
    const qc = client();
    holdStream("p1");
    streamOpened("p1", false, 500);
    qc.setQueryData(keys.threads("p1"), [thread(1)]);
    qc.setQueryData(keys.coordinator("p1"), { conversation_id: "c_lead" });
    await qc.fetchQuery({ queryKey: keys.tasks("t1"), queryFn: async () => [] });
    await qc.fetchQuery({ queryKey: keys.messages("c_lead"), queryFn: async () => ({ pages: [], pageParams: [] }) });
    await qc.fetchQuery({ queryKey: keys.tasks("t9"), queryFn: async () => [] });
    const stale = (key: readonly unknown[]) => liveStaleTime(qc.getQueryCache().find({ queryKey: key, exact: true })!, 1001);
    expect(stale(keys.tasks("t1"))).toBeGreaterThan(DEFAULT_STALE_MS);
    expect(stale(keys.messages("c_lead"))).toBeGreaterThan(DEFAULT_STALE_MS);
    expect(stale(keys.tasks("t9"))).toBe(DEFAULT_STALE_MS);
  });

  it("a thread opened by number (no list cached) belongs to its project through its full view or the number lookup", async () => {
    const qc = client();
    holdStream("p1");
    streamOpened("p1", false, 500);
    qc.setQueryData(keys.threadNo("p1", 4), "t4"); // what useThreadByNo stores: the id (no keys.thread("t4") cached)
    qc.setQueryData(keys.thread("t5"), thread(5));
    await qc.fetchQuery({ queryKey: keys.messages("t4"), queryFn: async () => ({ pages: [], pageParams: [] }) });
    await qc.fetchQuery({ queryKey: keys.questions("t5"), queryFn: async () => [] });
    const stale = (key: readonly unknown[]) => liveStaleTime(qc.getQueryCache().find({ queryKey: key, exact: true })!, 1001);
    expect(stale(keys.messages("t4"))).toBeGreaterThan(DEFAULT_STALE_MS);
    expect(stale(keys.questions("t5"))).toBeGreaterThan(DEFAULT_STALE_MS);
  });
});

describe("events patch instead of refetching", () => {
  const dl = (id: string, patch: Partial<DeliverableView> = {}): DeliverableView => ({
    id, project_id: "p1", thread_no: 3, kind: "doc", title: id, url: "", detail: {}, published_by: "dev-1", created_at: "", updated_at: "", ...patch,
  });
  const ids = (qc: QueryClient, key: readonly unknown[]) => qc.getQueryData<{ items: DeliverableView[] }>(key)?.items.map((d) => `${d.id}:${d.title}`);

  it("a deliverable frame is written into the lists it belongs in; only search lists refetch", () => {
    const qc = client();
    const spy = vi.spyOn(qc, "invalidateQueries");
    qc.setQueryData(keys.deliverablesByIds("p1", ["dl_a", "dl_b"]), { items: [dl("dl_a")] });
    qc.setQueryData(keys.deliverablesByIds("p1", ["dl_x"]), { items: [] });
    qc.setQueryData(keys.threadDeliverables("p1", 3), { items: [dl("dl_a")] });
    qc.setQueryData(keys.threadDeliverables("p1", 4), { items: [] });
    qc.setQueryData(keys.deliverables("p1", "", "", true), { items: [dl("dl_a")], next_cursor: null });
    qc.setQueryData(keys.deliverables("p1", "design", "", false), { items: [] });
    qc.setQueryData(keys.deliverables("p1", "", "spec", false), { items: [] });
    applyProjectEvent(qc, "p1", "deliverable", { deliverable: dl("dl_b") });
    applyProjectEvent(qc, "p1", "deliverable", { deliverable: dl("dl_a", { title: "v2" }) });
    expect(ids(qc, keys.deliverablesByIds("p1", ["dl_a", "dl_b"]))).toEqual(["dl_b:dl_b", "dl_a:v2"]);
    expect(ids(qc, keys.deliverablesByIds("p1", ["dl_x"]))).toEqual([]);
    expect(ids(qc, keys.threadDeliverables("p1", 3))).toEqual(["dl_b:dl_b", "dl_a:v2"]);
    expect(ids(qc, keys.threadDeliverables("p1", 4))).toEqual([]);
    expect(ids(qc, keys.deliverables("p1", "", "", true))).toEqual(["dl_b:dl_b", "dl_a:v2"]);
    expect(ids(qc, keys.deliverables("p1", "design", "", false))).toEqual([]);
    const all = spy.mock.calls.map((c) => JSON.stringify((c[0] as { queryKey: unknown }).queryKey));
    const files = [JSON.stringify(keys.deliverableFilesAll("dl_b")), JSON.stringify(keys.deliverableFilesAll("dl_a"))];
    expect(all.filter((k) => files.includes(k))).toEqual(files);
    const invalidated = all.filter((k) => !files.includes(k));
    expect(invalidated).toEqual([JSON.stringify(keys.deliverables("p1", "", "spec", false)), JSON.stringify(keys.deliverables("p1", "", "spec", false))]);
    expect(invalidated).not.toContain(JSON.stringify(keys.allDeliverables("p1")));
  });

  it("a delete frame drops the id from every list that has it, and no stub is left", () => {
    const qc = client();
    qc.setQueryData(keys.deliverablesByIds("p1", ["dl_a", "dl_b"]), { items: [dl("dl_a"), dl("dl_b")] });
    qc.setQueryData(keys.threadDeliverables("p1", 3), { items: [dl("dl_a")] });
    qc.setQueryData(keys.deliverables("p1", "", "", true), { items: [dl("dl_b"), dl("dl_a")], next_cursor: null, storage_bytes: 9 });
    qc.setQueryData(keys.deliverables("p1", "design", "", false), { items: [dl("dl_c", { kind: "design" })] });
    applyProjectEvent(qc, "p1", "deliverable", { deliverable: { id: "dl_a" }, op: "delete" });
    expect(ids(qc, keys.deliverablesByIds("p1", ["dl_a", "dl_b"]))).toEqual(["dl_b:dl_b"]);
    expect(ids(qc, keys.threadDeliverables("p1", 3))).toEqual([]);
    expect(ids(qc, keys.deliverables("p1", "", "", true))).toEqual(["dl_b:dl_b"]);
    expect(qc.getQueryData<{ storage_bytes: number }>(keys.deliverables("p1", "", "", true))?.storage_bytes).toBe(9);
    expect(ids(qc, keys.deliverables("p1", "design", "", false))).toEqual(["dl_c:dl_c"]);
  });

  it("a delete frame that arrives while the list is refetched is applied to the result, not turned into a stub", async () => {
    const qc = client();
    const key = keys.deliverables("p1", "", "", true);
    qc.setQueryData(key, { items: [dl("dl_a"), dl("dl_b")] });
    const refetch = deferred<{ items: DeliverableView[] }>();
    const done = qc.fetchQuery({ queryKey: key, queryFn: () => refetch.promise, staleTime: 0 });
    applyProjectEvent(qc, "p1", "deliverable", { deliverable: { id: "dl_a" }, op: "delete" });
    refetch.resolve({ items: [dl("dl_a"), dl("dl_b")] }); // the snapshot was read before the delete
    await done;
    expect(ids(qc, key)).toEqual(["dl_b:dl_b"]);
  });

  it("the unfiltered lists refetch their 已使用 at most once per window; filtered ones do not", () => {
    vi.useFakeTimers();
    const qc = client();
    const spy = vi.spyOn(qc, "invalidateQueries");
    qc.setQueryData(keys.deliverables("p1", "", "", true), { items: [] });
    qc.setQueryData(keys.deliverables("p1", "design", "", false), { items: [] });
    qc.setQueryData(keys.threadDeliverables("p1", 3), { items: [] });
    applyProjectEvent(qc, "p1", "deliverable", { deliverable: dl("dl_a") });
    applyProjectEvent(qc, "p1", "deliverable", { deliverable: { id: "dl_a" }, op: "delete" });
    const refetched = () => spy.mock.calls.map((c) => JSON.stringify((c[0] as { queryKey: unknown }).queryKey));
    expect(refetched()).not.toContain(JSON.stringify(keys.deliverables("p1", "", "", true)));
    vi.advanceTimersByTime(STORAGE_REFRESH_MS);
    const main = refetched().filter((k) => k === JSON.stringify(keys.deliverables("p1", "", "", true)));
    expect(main).toHaveLength(1);
    expect(refetched()).not.toContain(JSON.stringify(keys.deliverables("p1", "design", "", false)));
    expect(refetched()).not.toContain(JSON.stringify(keys.threadDeliverables("p1", 3)));
  });

  it("a lone image does not go into lists without images", () => {
    const qc = client();
    qc.setQueryData(keys.deliverables("p1", "", "", true), { items: [] });
    qc.setQueryData(keys.deliverables("p1", "", "", false), { items: [] });
    applyProjectEvent(qc, "p1", "deliverable", { deliverable: dl("dl_i", { detail: { hosted: true, render: "image" } }) });
    expect(ids(qc, keys.deliverables("p1", "", "", true))).toEqual([]);
    expect(ids(qc, keys.deliverables("p1", "", "", false))).toEqual(["dl_i:dl_i"]);
  });

  it("a thread frame keeps the list's order: pinned first, then the highest number", () => {
    const qc = new QueryClient();
    const pinned = thread(2, { pinned_at: "2026-11-20T00:00:00Z" });
    qc.setQueryData(keys.threads("p1"), [pinned, thread(4), thread(3), thread(1)]);
    applyProjectEvent(qc, "p1", "thread", { thread: thread(1, { last_activity_at: "2026-12-01T00:00:00Z" }) });
    applyProjectEvent(qc, "p1", "thread", { thread: thread(5) });
    expect(qc.getQueryData<ThreadView[]>(keys.threads("p1"))?.map((t) => t.no)).toEqual([2, 5, 4, 3, 1]);
  });
  it("a burst of thread and question frames refetches the waiting list once", () => {
    vi.useFakeTimers();
    const qc = client();
    const spy = vi.spyOn(qc, "invalidateQueries");
    qc.setQueryData(keys.threads("p1"), [thread(1)]);
    applyProjectEvent(qc, "p1", "thread", { thread: thread(1, { title: "a" }) });
    applyProjectEvent(qc, "p1", "thread", { thread: thread(1, { title: "b" }) });
    applyProjectEvent(qc, "p1", "question", { thread_no: 1, question: { id: "q1", thread_no: 1 } });
    const waiting = () => spy.mock.calls.filter((c) => JSON.stringify((c[0] as { queryKey: unknown }).queryKey) === JSON.stringify(keys.waiting("p1")));
    const milestones = () => spy.mock.calls.filter((c) => JSON.stringify((c[0] as { queryKey: unknown }).queryKey) === JSON.stringify(keys.milestones("p1")));
    qc.setQueryData(keys.milestones("p1"), { state: "ready", items: [], rev: "1" });
    qc.setQueryData(keys.milestoneThreads("p1", "m1"), []);
    expect(waiting()).toHaveLength(0);
    expect(milestones()).toHaveLength(0);
    vi.advanceTimersByTime(WAITING_REFRESH_MS);
    expect(waiting()).toHaveLength(1);
    expect(milestones()).toHaveLength(1);
    expect(qc.getQueryState(keys.milestones("p1"))?.isInvalidated).toBe(true);
    expect(qc.getQueryState(keys.milestoneThreads("p1", "m1"))?.isInvalidated).toBe(true);
    expect(qc.getQueryData<ThreadView[]>(keys.threads("p1"))![0].title).toBe("b");
  });
});

describe("batchById", () => {
  it("merges the calls of one tick per group, gives each caller its own ids, chunks by max", async () => {
    const load = vi.fn(async (_g: string, ids: string[]) => ids.filter((id) => id !== "nope").map((id) => ({ id })));
    const get = batchById(load, (x) => x.id, 2);
    const [a, b, c] = await Promise.all([get("p1", ["x", "y"]), get("p1", ["y", "z", "nope"]), get("p2", ["x"])]);
    expect(a).toEqual([{ id: "x" }, { id: "y" }]);
    expect(b).toEqual([{ id: "y" }, { id: "z" }]);
    expect(c).toEqual([{ id: "x" }]);
    expect(load.mock.calls).toEqual([
      ["p1", ["x", "y"]],
      ["p1", ["z", "nope"]],
      ["p2", ["x"]],
    ]);
    await get("p1", ["w"]); // a later tick is a new batch
    expect(load).toHaveBeenCalledTimes(4);
  });

  it("a failed request rejects every caller of the batch", async () => {
    const get = batchById(async () => Promise.reject(new Error("boom")), (x: { id: string }) => x.id);
    const results = await Promise.allSettled([get("p1", ["a"]), get("p1", ["b"])]);
    expect(results.map((r) => r.status)).toEqual(["rejected", "rejected"]);
  });

  it("the deliverable cards of several messages make one request", async () => {
    const spy = vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
      const url = new URL((input as Request).url);
      const items = (url.searchParams.get("ids") ?? "").split(",").map((id) => ({ id, title: id }));
      return new Response(JSON.stringify({ items, next_cursor: null }), { status: 200, headers: { "Content-Type": "application/json" } });
    });
    const qc = client();
    const Card = defineComponent({
      props: { ids: { type: Array as () => string[], required: true } },
      setup(props) {
        const q = useDeliverablesByIds("p1", () => props.ids);
        return () => h("i", (q.data.value?.items ?? []).map((d) => d.id).join(","));
      },
    });
    const List = defineComponent(() => () => h("div", [h(Card, { ids: ["dl_1"] }), h(Card, { ids: ["dl_2", "dl_1"] }), h(Card, { ids: ["dl_3"] })]));
    const w = mount(List, { global: { plugins: [[VueQueryPlugin, { queryClient: qc }]] as never[] } });
    await flushPromises();
    expect(spy).toHaveBeenCalledTimes(1);
    expect(new URL((spy.mock.calls[0][0] as Request).url).searchParams.get("ids")).toBe("dl_1,dl_2,dl_3");
    expect(w.findAll("i").map((x) => x.text())).toEqual(["dl_1", "dl_2,dl_1", "dl_3"]);
  });
});
