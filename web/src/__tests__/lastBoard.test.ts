// @vitest-environment jsdom
// Switching back to a project restores its board as the user left it (lastBoard.ts): the open thread and tab, a
// closed panel or the library, per user and project, across reloads; a restored thread gone since falls back to the list.
import { QueryClient, VueQueryPlugin } from "@tanstack/vue-query";
import { flushPromises, mount } from "@vue/test-utils";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { defineComponent, h } from "vue";
import { createMemoryHistory, createRouter, RouterView } from "vue-router";
import { keys } from "@/api/queries";
import { boardAddress, boardLink, boardTarget, rememberBoard, resetBoardMemory, restoreLink, threadGone } from "@/components/shell/lastBoard";
import ThreadRoute from "@/pages/ThreadRoute.vue";

vi.mock("@/pages/Main.vue", () => ({ default: defineComponent({ props: { openNo: Number, view: String }, setup: (p) => () => h("div", { "data-main": p.openNo }) }) }));
vi.mock("@/pages/ThreadPage.vue", () => ({ default: defineComponent({ setup: () => () => h("div") }) }));

beforeEach(() => {
  localStorage.clear();
  resetBoardMemory();
});

describe("boardAddress", () => {
  it("keeps board pages and valid panel/sheet queries only", () => {
    expect(boardAddress("/projects/p1")).toEqual({ pid: "p1", to: "/projects/p1" });
    expect(boardAddress("/projects/p1/threads/3")?.to).toBe("/projects/p1/threads/3");
    expect(boardAddress("/projects/p1/threads/3/tasks")?.to).toBe("/projects/p1/threads/3/tasks");
    expect(boardAddress("/projects/p1", { panel: "none", msg: "9", sheet: "threads" })?.to).toBe("/projects/p1?panel=none&sheet=threads");
    expect(boardAddress("/projects/p1", { sheet: "library", msg: "9" })?.to).toBe("/projects/p1?sheet=library");
    expect(boardAddress("/projects/p1", { sheet: "schedules" })?.to).toBe("/projects/p1?sheet=schedules");
    expect(boardAddress("/projects/p1", { sheet: "bogus" })?.to).toBe("/projects/p1");
    expect(boardAddress("/projects/p1/threads/3", { sheet: "threads" })?.to).toBe("/projects/p1/threads/3");
    expect(boardAddress("/projects/p1", { panel: "library" })?.to).toBe("/projects/p1?panel=library");
    expect(boardAddress("/projects/p1", { panel: "bogus" })?.to).toBe("/projects/p1");
  });
  it("ignores every other page", () => {
    for (const p of ["/projects", "/projects/new", "/projects/p1/settings", "/projects/p1/settings/memory", "/projects/p1/overview", "/projects/p1/deliverables", "/projects/p1/files", "/projects/p1/threads/3/full", "/projects/p1/threads/3/bogus", "/sessions/s1", "/inbox"])
      expect(boardAddress(p), p).toBeNull();
  });
});

describe("rememberBoard / boardTarget", () => {
  it("falls back to home without a record, for sessions and without a user", () => {
    expect(boardTarget("u", "/projects/p1")).toBe("/projects/p1");
    rememberBoard("u", "/projects/p1/threads/3");
    expect(boardTarget(null, "/projects/p1")).toBe("/projects/p1");
    expect(boardTarget("u", "/sessions/p1")).toBe("/sessions/p1");
    expect(boardTarget("u", "/projects")).toBe("/projects");
  });
  it("is kept per user and project", () => {
    rememberBoard("u", "/projects/p1/threads/3/tasks");
    rememberBoard("u", "/projects/p2", { panel: "none" });
    rememberBoard("v", "/projects/p1/threads/9");
    expect(boardTarget("u", "/projects/p1")).toBe("/projects/p1/threads/3/tasks");
    expect(boardTarget("u", "/projects/p2")).toBe("/projects/p2?panel=none");
    expect(boardTarget("v", "/projects/p1")).toBe("/projects/p1/threads/9");
    expect(boardTarget("v", "/projects/p2")).toBe("/projects/p2");
  });
  it("records going back to the list, and ignores pages that are not boards", () => {
    rememberBoard("u", "/projects/p1/threads/3");
    rememberBoard("u", "/projects/p1/settings");
    expect(boardTarget("u", "/projects/p1")).toBe("/projects/p1/threads/3");
    rememberBoard("u", "/projects/p1");
    expect(boardTarget("u", "/projects/p1")).toBe("/projects/p1");
    expect(localStorage.getItem("board:v1:u:p1")).toBeNull();
  });
  it("survives a reload (localStorage) and refuses a stored address of another project", () => {
    rememberBoard("u", "/projects/p1", { panel: "none" });
    resetBoardMemory();
    expect(boardTarget("u", "/projects/p1")).toBe("/projects/p1?panel=none");
    localStorage.setItem("board:v1:u:p2", "/projects/p1/threads/3");
    localStorage.setItem("board:v1:u:p3", "https://evil.example/");
    expect(boardTarget("u", "/projects/p2")).toBe("/projects/p2");
    expect(boardTarget("u", "/projects/p3")).toBe("/projects/p3");
  });
  it("links a restored board with its query and the restored mark", () => {
    rememberBoard("u", "/projects/p1", { panel: "none" });
    expect(boardLink("u", "/projects/p1")).toEqual({ path: "/projects/p1", query: { panel: "none" }, state: { boardRestored: true } });
    rememberBoard("u", "/projects/p1", { sheet: "threads" });
    expect(boardLink("u", "/projects/p1")).toEqual({ path: "/projects/p1", query: { sheet: "threads" }, state: { boardRestored: true } });
    expect(boardLink("u", "/projects/p2")).toBe("/projects/p2");
  });
});

describe("threadGone", () => {
  const threads = [
    { no: 3, status: "running" as const },
    { no: 7, status: "archived" as const },
  ];
  it("is true for a deleted or archived thread only", () => {
    expect(threadGone(threads, 3)).toBe(false);
    expect(threadGone(threads, 7)).toBe(true);
    expect(threadGone(threads, 5)).toBe(true);
    expect(threadGone(threads, null)).toBe(false);
  });
});

describe("ThreadRoute: a restored thread gone since", () => {
  async function open(to: Parameters<ReturnType<typeof createRouter>["push"]>[0], threads?: unknown[], others: Record<string, unknown[]> = {}) {
    const qc = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity, retry: false } } });
    if (threads) qc.setQueryData(keys.threads("p1"), threads);
    for (const [pid, list] of Object.entries(others)) qc.setQueryData(keys.threads(pid), list);
    const router = createRouter({
      history: createMemoryHistory(),
      routes: [
        { path: "/projects/:pid", component: { render: () => h("p", "list") } },
        { path: "/projects/:pid/threads/:no", component: ThreadRoute },
      ],
    });
    await router.push(to);
    const w = mount(RouterView, { global: { plugins: [[VueQueryPlugin, { queryClient: qc }], router] as never[] } });
    await flushPromises();
    return { w, router, qc };
  }
  const listed = [
    { no: 3, status: "running" },
    { no: 7, status: "archived" },
  ];

  it("goes back to the list when restoring a deleted or archived thread", async () => {
    for (const no of [5, 7]) {
      const { router } = await open(restoreLink(`/projects/p1/threads/${no}`), listed);
      expect(router.currentRoute.value.fullPath).toBe("/projects/p1");
    }
  });
  it("keeps a restored thread that is still there, and an archived one opened on purpose", async () => {
    expect((await open(restoreLink("/projects/p1/threads/3"), listed)).router.currentRoute.value.fullPath).toBe("/projects/p1/threads/3");
    expect((await open("/projects/p1/threads/7", listed)).router.currentRoute.value.fullPath).toBe("/projects/p1/threads/7");
  });
  it("checks again when the page is reused for another project's thread", async () => {
    const { router } = await open("/projects/p1/threads/3", listed, { p2: [{ no: 4, status: "running" }] });
    await router.push(restoreLink("/projects/p2/threads/4"));
    await flushPromises();
    expect(router.currentRoute.value.fullPath).toBe("/projects/p2/threads/4");
    await router.push(restoreLink("/projects/p1/threads/5"));
    await flushPromises();
    expect(router.currentRoute.value.fullPath).toBe("/projects/p1");
    await router.push("/projects/p1/threads/3");
    await router.push(restoreLink("/projects/p2/threads/9"));
    await flushPromises();
    expect(router.currentRoute.value.fullPath).toBe("/projects/p2");
  });
  it("leaves a thread opened on purpose while a restored one was still loading", async () => {
    let answer = (_: Response) => {};
    vi.stubGlobal("fetch", vi.fn(() => new Promise<Response>((r) => (answer = r))));
    const { router } = await open(restoreLink("/projects/p1/threads/3"));
    await router.push("/projects/p1/threads/7");
    answer(new Response(JSON.stringify(listed), { headers: { "content-type": "application/json" } }));
    await flushPromises();
    expect(router.currentRoute.value.fullPath).toBe("/projects/p1/threads/7");
    vi.unstubAllGlobals();
  });
  it("waits for the thread list instead of leaving while it loads", async () => {
    let answer = (_: Response) => {};
    vi.stubGlobal("fetch", vi.fn(() => new Promise<Response>((r) => (answer = r))));
    const { router } = await open(restoreLink("/projects/p1/threads/3"));
    expect(router.currentRoute.value.fullPath).toBe("/projects/p1/threads/3");
    answer(new Response("[]", { headers: { "content-type": "application/json" } }));
    await flushPromises();
    expect(router.currentRoute.value.fullPath).toBe("/projects/p1");
    vi.unstubAllGlobals();
  });
});
