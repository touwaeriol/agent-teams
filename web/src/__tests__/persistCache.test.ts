// @vitest-environment jsdom
// #75 F3: the query cache on disk. Restored data shows at once and is refetched (never fresh), it
// belongs to one user and one build, logging out or a 401 wipes it, only the listed keys are
// written (messages: the newest page), the record has a size limit, and a send into a restored
// chat trusts only the POST's reply until the chat was refetched.
import { QueryClient, VueQueryPlugin } from "@tanstack/vue-query";
import { flushPromises, mount } from "@vue/test-utils";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { defineComponent, h } from "vue";
import { pendingOf, resetPending, sendMessage, confirmedKeys } from "@/api/pending";
import { persistCache, persisted, restoreCache, snapshot } from "@/api/persistCache";
import { prefetchThread, resetPrefetch } from "@/api/prefetch";
import { keys, useThreads, type MessagePages } from "@/api/queries";
import type { MessageView, ThreadView } from "@/api/views";
import { memoryStore } from "@/lib/idbStore";
import { holdStream, isRestored, liveStaleTime, liveWrite, noteCursor, resetStreams, streamCursor, streamOpened, trackFetches } from "@/lib/liveCache";
import { thread } from "./fixtures";

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
const msg = (id: string, content = "hi", patch: Partial<MessageView> = {}): MessageView => ({
  id, role: "user", author: "u1", kind: "chat", content, meta: {}, created_at: "2026-11-29T00:00:00Z", ...patch,
});
const pages = (...ids: string[][]): MessagePages => ({
  pages: ids.map((p, i) => ({ items: p.map((id) => msg(id)), next_cursor: i < ids.length - 1 ? `cur${i}` : null })),
  pageParams: ids.map((_, i) => (i ? `cur${i - 1}` : undefined)),
});

function client() {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: 5000 } } });
  trackFetches(qc);
  return qc;
}

/** Every persistCache of a test is stopped after it (its cross-tab channel must not reach the next tests). */
const stops: (() => void)[] = [];
const persist = (...a: Parameters<typeof persistCache>) => {
  const stop = persistCache(...a);
  stops.push(stop);
  return stop;
};

/** A client with what a session of user u1 cached, written to a store. */
async function saved(build = "b1", user = "u1") {
  const store = memoryStore();
  const qc = client();
  persist(qc, store, build, undefined, 0);
  qc.setQueryData(keys.me, { id: user, email: `${user}@x` });
  qc.setQueryData(keys.projects, [{ id: "p1", name: "A" }]);
  qc.setQueryData(keys.threads("p1"), [thread(2), thread(1)]);
  qc.setQueryData(keys.thread("t1"), thread(1));
  qc.setQueryData(keys.tasks("t1"), []);
  qc.setQueryData(keys.messages("t1"), pages(["30", "31"], ["20", "21"], ["10"]));
  qc.setQueryData(keys.office("p1"), { threads: [] }); // not listed
  qc.setQueryData(keys.scheduling, { warn: 80 }); // under "me", not the user
  qc.setQueryData(keys.search("p1", "x"), { threads: [] });
  await vi.advanceTimersByTimeAsync(1);
  return store;
}

const record = (store: ReturnType<typeof memoryStore>) =>
  store.data.get("cache") as { user: string; build: string; state: { queries: { queryKey: unknown[]; state: { data: unknown } }[] } } | undefined;

beforeEach(() => {
  vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
  resetStreams();
  resetPending();
});
afterEach(() => {
  stops.splice(0).forEach((stop) => stop());
  vi.useRealTimers();
  vi.restoreAllMocks();
});

describe("what is written", () => {
  it("only the listed keys, messages with their newest page only", async () => {
    const store = await saved();
    const rec = record(store)!;
    expect(rec.user).toBe("u1");
    expect(rec.build).toBe("b1");
    expect(rec.state.queries.map((q) => JSON.stringify(q.queryKey)).sort()).toEqual(
      [keys.me, keys.messages("t1"), keys.projects, keys.tasks("t1"), keys.thread("t1"), keys.threads("p1")].map((k) => JSON.stringify(k)).sort(),
    );
    const m = rec.state.queries.find((q) => q.queryKey[2] === "messages")!.state.data as MessagePages;
    expect(m.pages.map((p) => p.items.map((x) => x.id))).toEqual([["30", "31"]]);
    expect(m.pageParams).toEqual([undefined]);
  });

  it("the white list", () => {
    for (const k of [keys.me, keys.projects, keys.project("p1"), keys.home("p1"), keys.milestones("p1"), keys.observer("p1"), keys.threads("p1"), keys.coordinator("p1"), keys.waiting("p1"), keys.thread("t1"), keys.tasks("t1"), keys.members("t1"), keys.messages("c1"), keys.questions("c1"), keys.deliverables("p1", "", "", true)])
      expect(persisted(k)).toBe(true);
    // The board's strip only: no other kind, search, lone images or thread list of deliverables.
    for (const k of [keys.scheduling, keys.sessions, keys.office("p1"), keys.overview("p1"), keys.mail("t1"), keys.contextDetail("c1"), keys.nodes, keys.deliverables("p1"),
      keys.deliverables("p1", "design", "", true), keys.deliverables("p1", "", "x", true), keys.threadDeliverables("p1", 3), keys.allDeliverables("p1")])
      expect(persisted(k)).toBe(false);
  });

  it("stays under the size limit: the user, then the newest queries", () => {
    const qc = client();
    qc.setQueryData(keys.thread("t8"), thread(8), { updatedAt: 1 });
    qc.setQueryData(keys.threads("p1"), [thread(1, { brief: "x".repeat(5000) })], { updatedAt: 3 });
    qc.setQueryData(keys.me, { id: "u1" }, { updatedAt: 0 });
    qc.setQueryData(keys.thread("t9"), thread(9), { updatedAt: 2 });
    const kept = snapshot(qc, 2000).queries.map((q) => q.queryKey.join("/"));
    expect(kept).toEqual(["me", "t/t9"]); // the big list does not fit, the next newest does, the oldest no more
  });

  it("writes at most once per window", async () => {
    const store = memoryStore();
    const set = vi.spyOn(store, "set");
    const qc = client();
    persist(qc, store, "b1", undefined, 1000);
    qc.setQueryData(keys.me, { id: "u1" });
    for (let i = 0; i < 5; i++) qc.setQueryData(keys.threads("p1"), [thread(i + 1)]);
    await vi.advanceTimersByTimeAsync(1000);
    expect(set).toHaveBeenCalledTimes(1);
  });
});

describe("restore", () => {
  it("shows the restored list at once, then refetches it; restored data is never fresh, even patched", async () => {
    const store = await saved();
    const qc = client();
    expect(await restoreCache(qc, store, "b1")).toBe("u1");
    const q = qc.getQueryCache().find({ queryKey: keys.threads("p1"), exact: true })!;
    expect(isRestored(q)).toBe(true);
    holdStream("p1");
    streamOpened("p1", false, 0);
    liveWrite<ThreadView[]>(qc, keys.threads("p1"), (l) => l?.map((t) => ({ ...t, title: "patched" }))); // an event before the refetch
    expect(liveStaleTime(q)).toBe(0);
    let answer!: (r: Response) => void;
    const fetchSpy = vi.spyOn(globalThis, "fetch").mockImplementation(() => new Promise<Response>((r) => (answer = r)));
    const List = defineComponent(() => {
      const threads = useThreads("p1");
      return () => h("ul", (threads.data.value ?? []).map((t) => h("li", t.title)));
    });
    const w = mount(List, { global: { plugins: [[VueQueryPlugin, { queryClient: qc }]] as never[] } });
    expect(w.findAll("li").map((x) => x.text())).toEqual(["patched", "patched"]); // before the server answered
    await flushPromises();
    expect(fetchSpy).toHaveBeenCalledTimes(1);
    answer(json([thread(3, { title: "fresh" })]));
    await flushPromises();
    expect(w.findAll("li").map((x) => x.text())).toEqual(["fresh"]);
    expect(isRestored(q)).toBe(false);
  });

  it("another build's record is not restored; no store (no IndexedDB) restores and writes nothing", async () => {
    const store = await saved("old");
    const qc = client();
    expect(await restoreCache(qc, store, "b2")).toBeUndefined();
    expect(qc.getQueryData(keys.threads("p1"))).toBeUndefined();
    expect(await restoreCache(qc, null, "b2")).toBeUndefined();
    expect(() => persist(qc, null, "b2")()).not.toThrow();
  });

  it("a slow disk does not hold the start up", async () => {
    const qc = client();
    const slow = { get: () => new Promise<undefined>(() => {}), set: async () => {}, del: async () => {} };
    const done = restoreCache(qc, slow, "b1", 400);
    await vi.advanceTimersByTimeAsync(400);
    expect(await done).toBeUndefined();
  });
});

describe("whose cache", () => {
  it("another user signed in: the previous user's cache is wiped from memory and disk, the new one is written", async () => {
    const store = await saved();
    const qc = client();
    const user = await restoreCache(qc, store, "b1");
    persist(qc, store, "b1", user, 0);
    qc.setQueryData(keys.me, { id: "u2" }); // /api/me answered someone else
    expect(qc.getQueryData(keys.threads("p1"))).toBeUndefined();
    expect(record(store)).toBeUndefined();
    qc.setQueryData(keys.threads("p9"), [thread(1)]);
    await vi.advanceTimersByTimeAsync(1);
    expect(record(store)?.user).toBe("u2");
    expect(record(store)?.state.queries.map((q) => q.queryKey[1])).not.toContain("p1");
    const next = client();
    await restoreCache(next, store, "b1");
    expect(next.getQueryData(keys.threads("p1"))).toBeUndefined();
  });

  it("logging out or a 401 (me becomes null) wipes the cache; the same user answering keeps it", async () => {
    const store = await saved();
    const qc = client();
    persist(qc, store, "b1", await restoreCache(qc, store, "b1"), 0);
    qc.setQueryData(keys.me, { id: "u1", email: "new@x" });
    expect(record(store)).toBeDefined();
    expect(qc.getQueryData(keys.threads("p1"))).toBeDefined();
    qc.setQueryData(keys.me, null);
    expect(record(store)).toBeUndefined();
    expect(qc.getQueryData(keys.threads("p1"))).toBeUndefined();
    qc.setQueryData(keys.projects, []);
    await vi.advanceTimersByTimeAsync(1);
    expect(record(store)).toBeUndefined(); // nobody signed in: nothing written
  });
});

describe("whose cache: memory", () => {
  it("logging out or another user drops every query but me, the streams' cursors and what was prefetched", async () => {
    const calls: string[] = [];
    vi.stubGlobal("fetch", vi.fn(async (req: Request) => {
      calls.push(new URL(req.url, "http://x").pathname);
      return json(new URL(req.url, "http://x").pathname.endsWith("/messages") ? { items: [], next_cursor: null } : {});
    }));
    for (const next of [null, { id: "u2" }]) {
      resetPrefetch();
      const qc = client();
      persist(qc, memoryStore(), "b1", undefined, 0);
      qc.setQueryData(keys.me, { id: "u1" });
      qc.setQueryData(keys.office("p1"), { threads: [] }); // not on disk
      qc.setQueryData(keys.scheduling, { warn: 80 }); // under "me", but the user's
      noteCursor("p1", "ev-9");
      await prefetchThread(qc, "t1");
      const fetched = calls.length;
      qc.setQueryData(keys.me, next);
      expect(qc.getQueryCache().getAll().map((q) => q.queryKey)).toEqual([keys.me]);
      expect(streamCursor("p1")).toBeNull();
      await prefetchThread(qc, "t1"); // prefetched again for the next user
      expect(calls.length).toBeGreaterThan(fetched);
    }
    vi.unstubAllGlobals();
  });
});

describe("pending sends into a restored chat", () => {
  it("are blind until the chat was refetched: an old message with the same text does not confirm them", async () => {
    const store = await saved();
    const qc = client();
    await restoreCache(qc, store, "b1");
    let post!: (r: Response) => void;
    vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
      const req = input as Request;
      if (req.method === "POST") return new Promise<Response>((r) => (post = r));
      return json({ items: [msg("40"), msg("41", "again")], next_cursor: null });
    });
    void sendMessage(qc, { cid: "t1", content: "again" });
    const [p] = pendingOf("t1");
    expect(p.blind).toBe(true);
    // "41 again" was sent before the reload but is not in the restored page: it must not count as this send
    expect(confirmedKeys([msg("41", "again")], [p]).size).toBe(0);
    await qc.fetchQuery({ queryKey: keys.messages("t1"), queryFn: async () => pages(["40", "41"]), staleTime: 0 });
    void sendMessage(qc, { cid: "t1", content: "third" });
    expect(pendingOf("t1")[1].blind).toBe(false);
    post(json(msg("42", "again")));
  });
});
