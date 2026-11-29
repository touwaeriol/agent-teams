// @vitest-environment jsdom
// #75 t42: the cache on disk never stops the app (a broken record is dropped, a page that may not
// use IndexedDB runs without it), the real IndexedDB path (fake-indexeddb), the other tabs drop
// their cache when one logs out, gets a 401 or sees another user, and a 401 ends the session.
import "fake-indexeddb/auto";
import { QueryClient } from "@tanstack/vue-query";
import { IDBFactory } from "fake-indexeddb";
import { afterEach, describe, expect, it, vi } from "vitest";
import { ApiError } from "@/api/client";
import { DB_NAME, persistCache, restoreCache, startCache } from "@/api/persistCache";
import { keys } from "@/api/queries";
import { endSessionOn401 } from "@/api/session";
import { crossTab } from "@/lib/crossTab";
import { idbStore, memoryStore } from "@/lib/idbStore";
import { thread } from "./fixtures";

const tick = (ms = 30) => new Promise((r) => setTimeout(r, ms));
const stops: (() => void)[] = [];
afterEach(() => {
  stops.splice(0).forEach((s) => s());
  vi.restoreAllMocks();
});

describe("start up", () => {
  it("a broken record is deleted, whatever of it got in is dropped, and the start goes on", async () => {
    const store = memoryStore();
    store.data.set("cache", { build: "b1", user: "u1", state: { mutations: [], queries: [{ queryKey: ["me"], queryHash: '["me"]', state: { data: { id: "u1" }, dataUpdatedAt: 1, status: "success" } }, { queryKey: null }] } });
    const qc = new QueryClient();
    await expect(restoreCache(qc, store, "b1")).resolves.toBeUndefined();
    expect(store.data.has("cache")).toBe(false);
    expect(qc.getQueryData(keys.me)).toBeUndefined();
    const failing = { get: () => Promise.reject(new Error("disk")), set: async () => {}, del: vi.fn(async () => {}) };
    await expect(restoreCache(qc, failing, "b1")).resolves.toBeUndefined();
    expect(failing.del).toHaveBeenCalled();
  });

  it("a page that may not use IndexedDB (SecurityError) runs without the store", () => {
    expect(
      idbStore("x", () => {
        throw new DOMException("denied", "SecurityError");
      }),
    ).toBeNull();
    expect(idbStore("x", () => undefined)).toBeNull();
  });
});

describe("start up when the browser refuses", () => {
  it("a BroadcastChannel that cannot be opened: persistCache does not throw, the tabs fall back to the storage event, the app starts", async () => {
    vi.stubGlobal(
      "BroadcastChannel",
      class {
        constructor() {
          throw new DOMException("denied", "SecurityError");
        }
      },
    );
    try {
      const store = memoryStore();
      const qc = new QueryClient();
      await expect(startCache(qc, "b1", () => store)).resolves.toBeUndefined();
      qc.setQueryData(keys.me, null); // a logout still signals the other tabs, through localStorage
      expect(localStorage.getItem(`${DB_NAME}:signal`)).not.toBeNull();
      let stop: () => void = () => {};
      expect(() => (stop = persistCache(new QueryClient(), store, "b1"))).not.toThrow();
      stop();
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it("anything else failing, even synchronously, still lets the app start (without the disk)", async () => {
    const qc = new QueryClient();
    await expect(
      startCache(qc, "b1", () => {
        throw new Error("boom");
      }),
    ).resolves.toBeUndefined();
    const store = { get: () => Promise.reject(new Error("disk")), set: () => Promise.reject(new Error("disk")), del: async () => {} };
    await expect(startCache(qc, "b1", () => store)).resolves.toBeUndefined();
  });
});

describe("idbStore on IndexedDB (fake-indexeddb)", () => {
  it("writes, reads back from another connection, deletes; databases are apart", async () => {
    const idb = new IDBFactory();
    const a = idbStore("db-a", () => idb)!;
    await a.set("k", { n: 1, list: ["x"] });
    expect(await idbStore("db-a", () => idb)!.get("k")).toEqual({ n: 1, list: ["x"] });
    expect(await idbStore("db-b", () => idb)!.get("k")).toBeUndefined();
    await a.del("k");
    expect(await a.get("k")).toBeUndefined();
  });

  it("a database that will not open reads as empty and drops writes", async () => {
    const broken = { open: () => { throw new DOMException("no", "InvalidStateError"); } } as unknown as IDBFactory;
    const s = idbStore("x", () => broken)!;
    await expect(s.set("k", 1)).resolves.toBeUndefined();
    await expect(s.get("k")).resolves.toBeUndefined();
  });

  it("the cache round trip through IndexedDB", async () => {
    const store = idbStore(DB_NAME, () => new IDBFactory())!;
    const qc = new QueryClient();
    stops.push(persistCache(qc, store, "b1", undefined, 0));
    qc.setQueryData(keys.me, { id: "u1" });
    qc.setQueryData(keys.threads("p1"), [thread(1)]);
    await tick();
    const next = new QueryClient();
    expect(await restoreCache(next, store, "b1")).toBe("u1");
    expect(next.getQueryData(keys.threads("p1"))).toHaveLength(1);
  });
});

describe("other tabs", () => {
  /** Two tabs of user u1 over one disk, each with the thread list. */
  function tabs() {
    const store = memoryStore();
    const [a, b] = [new QueryClient(), new QueryClient()];
    for (const qc of [a, b]) {
      stops.push(persistCache(qc, store, "b1", undefined, 0));
      qc.setQueryData(keys.me, { id: "u1" });
      qc.setQueryData(keys.threads("p1"), [thread(1)]);
    }
    return { store, a, b };
  }

  it("logging out (or a 401) in one tab drops the other tab's cache and user, and it stops writing", async () => {
    const { store, a, b } = tabs();
    await tick();
    expect(store.data.has("cache")).toBe(true);
    a.setQueryData(keys.me, null);
    await tick();
    expect(b.getQueryData(keys.me)).toBeNull();
    expect(b.getQueryData(keys.threads("p1"))).toBeUndefined();
    b.setQueryData(keys.threads("p1"), [thread(2)]); // an event arrives in the other tab
    await tick();
    expect(store.data.has("cache")).toBe(false);
  });

  it("another user in one tab: the other tab drops u1's cache too", async () => {
    const { store, a, b } = tabs();
    await tick();
    a.setQueryData(keys.me, { id: "u2" });
    await tick();
    expect(b.getQueryData(keys.threads("p1"))).toBeUndefined();
    expect(b.getQueryData(keys.me)).toBeNull();
    a.setQueryData(keys.projects, []);
    await tick();
    expect((store.data.get("cache") as { user: string }).user).toBe("u2");
  });

  it("without BroadcastChannel the signal goes through the storage event", () => {
    const got = vi.fn();
    const one = crossTab("t", () => {}, null);
    const two = crossTab("t", got, null);
    one.post();
    const value = localStorage.getItem("t:signal");
    expect(value).not.toBeNull();
    window.dispatchEvent(new StorageEvent("storage", { key: "t:signal", newValue: value })); // what the other tab sees
    window.dispatchEvent(new StorageEvent("storage", { key: "other", newValue: "1" }));
    expect(got).toHaveBeenCalledTimes(1);
    one.close();
    two.close();
  });
});

describe("a 401 ends the session", () => {
  it("any query answering 401, /api/me included, drops the user; other errors do not", async () => {
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    stops.push(endSessionOn401(qc));
    qc.setQueryData(keys.me, { id: "u1" });
    await qc.fetchQuery({ queryKey: keys.threads("p1"), queryFn: () => Promise.reject(new ApiError(500, "boom")) }).catch(() => {});
    expect(qc.getQueryData(keys.me)).toEqual({ id: "u1" });
    await qc.fetchQuery({ queryKey: keys.threads("p1"), queryFn: () => Promise.reject(new ApiError(401, "no")), staleTime: 0 }).catch(() => {});
    expect(qc.getQueryData(keys.me)).toBeNull();
    qc.setQueryData(keys.me, { id: "u1" });
    await qc.fetchQuery({ queryKey: keys.me, queryFn: () => Promise.reject(new ApiError(401, "no")), staleTime: 0 }).catch(() => {});
    expect(qc.getQueryData(keys.me)).toBeNull();
  });
});
