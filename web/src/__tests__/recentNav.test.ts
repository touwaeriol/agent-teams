// @vitest-environment jsdom
import { beforeEach, describe, expect, it } from "vitest";
import { computed } from "vue";
import {
  forgetThread,
  MAX_RECENT_THREADS,
  MAX_VISITS,
  parseVisit,
  recentThreads,
  rememberVisit,
  resetRecentMemory,
  visitedAt,
} from "@/lib/recentNav";

beforeEach(() => {
  localStorage.clear();
  resetRecentMemory();
});

describe("parseVisit", () => {
  it("recognises project subpages, sessions and threads", () => {
    expect(parseVisit("/projects/p1")).toEqual({ id: "p1", thread: null });
    expect(parseVisit("/projects/p1/overview")).toEqual({ id: "p1", thread: null });
    expect(parseVisit("/projects/p1/settings/memory")).toEqual({ id: "p1", thread: null });
    expect(parseVisit("/projects/p1/deliverables/dl_1")).toEqual({ id: "p1", thread: null });
    expect(parseVisit("/projects/p1/files")).toEqual({ id: "p1", thread: null });
    expect(parseVisit("/projects/p1/office")).toEqual({ id: "p1", thread: null });
    expect(parseVisit("/projects/p1/threads/12")).toEqual({ id: "p1", thread: { pid: "p1", no: 12 } });
    expect(parseVisit("/projects/p1/threads/12/tasks")).toEqual({ id: "p1", thread: { pid: "p1", no: 12 } });
    expect(parseVisit("/projects/p1/threads/12/full?panel=none")).toEqual({ id: "p1", thread: { pid: "p1", no: 12 } });
    expect(parseVisit("/sessions/s1")).toEqual({ id: "s1", thread: null });
  });

  it("ignores non-item pages and invalid thread numbers", () => {
    for (const p of ["/", "/login", "/projects", "/projects/", "/projects/new", "/sessions", "/sessions/new", "/sessions/s1/extra", "/inbox", "/me", "/settings/team", "/admin/users"]) {
      expect(parseVisit(p), p).toBeNull();
    }
    expect(parseVisit("/projects/p1/threads/0")).toEqual({ id: "p1", thread: null });
    expect(parseVisit("/projects/p1/threads/abc")).toEqual({ id: "p1", thread: null });
  });
});

describe("rememberVisit / visitedAt / recentThreads", () => {
  it("tracks visits and threads in MRU order and updates reactive readers", () => {
    const latest = computed(() => recentThreads("u1").map((t) => `${t.pid}#${t.no}`));
    expect(latest.value).toEqual([]);

    rememberVisit("u1", "/projects/p1");
    rememberVisit("u1", "/sessions/s1");
    rememberVisit("u1", "/projects/p2/threads/3");
    rememberVisit("u1", "/projects/p1/threads/12/tasks");
    rememberVisit("u1", "/projects/p2/threads/3");

    expect([...visitedAt("u1").keys()]).toEqual(["p2", "p1", "s1"]);
    expect(visitedAt("u1").get("p2")!).toBeGreaterThan(visitedAt("u1").get("p1")!);
    expect(visitedAt("u1").get("p1")!).toBeGreaterThan(visitedAt("u1").get("s1")!);
    expect(latest.value).toEqual(["p2#3", "p1#12"]);
  });

  it("enforces LRU caps: 50 projects/sessions and 20 threads", () => {
    for (let i = 1; i <= 60; i++) rememberVisit("u1", i % 2 === 0 ? `/projects/p${i}` : `/sessions/s${i}`);
    const visits = visitedAt("u1");
    expect(visits.size).toBe(MAX_VISITS);
    expect(visits.has("p60")).toBe(true);
    expect(visits.has("s11")).toBe(true);
    expect(visits.has("p10")).toBe(false);
    expect(visits.has("s1")).toBe(false);

    for (let no = 1; no <= 25; no++) rememberVisit("u1", `/projects/p1/threads/${no}`);
    const threads = recentThreads("u1");
    expect(threads).toHaveLength(MAX_RECENT_THREADS);
    expect(threads[0]).toMatchObject({ pid: "p1", no: 25 });
    expect(threads.at(-1)).toMatchObject({ pid: "p1", no: 6 });
    expect(threads.some((t) => t.no === 5)).toBe(false);
  });

  it("isolates state per user and ignores anonymous calls", () => {
    rememberVisit(null, "/projects/p1/threads/1");
    rememberVisit(undefined, "/projects/p1/threads/1");
    expect(visitedAt(null).size).toBe(0);
    expect(recentThreads(undefined)).toEqual([]);

    rememberVisit("alice", "/projects/p1/threads/1");
    rememberVisit("bob", "/projects/p2/threads/9");
    expect([...visitedAt("alice").keys()]).toEqual(["p1"]);
    expect([...visitedAt("bob").keys()]).toEqual(["p2"]);
    expect(recentThreads("alice").map((t) => t.no)).toEqual([1]);
    expect(recentThreads("bob").map((t) => t.no)).toEqual([9]);
  });

  it("restores from localStorage after a reload and tolerates malformed storage", () => {
    rememberVisit("u1", "/projects/p1/threads/7");
    rememberVisit("u1", "/sessions/s2");
    expect(localStorage.getItem("recent:v1:u1")).not.toBeNull();

    resetRecentMemory();
    expect([...visitedAt("u1").keys()]).toEqual(["s2", "p1"]);
    expect(recentThreads("u1")).toMatchObject([{ pid: "p1", no: 7 }]);

    localStorage.setItem("recent:v1:u2", "{broken-json");
    expect(visitedAt("u2").size).toBe(0);
    expect(recentThreads("u2")).toEqual([]);

    localStorage.setItem(
      "recent:v1:u3",
      JSON.stringify({
        visits: [["new", 100], ["bad/id", 90], ["ok", 80], ["ok", 50]],
        threads: [{ pid: "p1", no: 0, at: 50 }, { pid: "p1", no: 4, at: 70 }, { pid: "p1", no: 4, at: 30 }],
      }),
    );
    expect([...visitedAt("u3").entries()]).toEqual([["ok", 80]]);
    expect(recentThreads("u3")).toEqual([{ pid: "p1", no: 4, at: 70 }]);
  });

  it("forgetThread removes matching thread only and persists across reload", () => {
    rememberVisit("u1", "/projects/p1/threads/3");
    rememberVisit("u1", "/projects/p2/threads/3");
    rememberVisit("u1", "/projects/p1/threads/8");

    forgetThread("u1", "p1", 3);
    expect(recentThreads("u1").map((t) => `${t.pid}#${t.no}`)).toEqual(["p1#8", "p2#3"]);

    resetRecentMemory();
    expect(recentThreads("u1").map((t) => `${t.pid}#${t.no}`)).toEqual(["p1#8", "p2#3"]);
  });
});
