// @vitest-environment jsdom
// K5 (#83 t16): router.afterEach writes lastBoard and recentNav together (and writes neither on
// navigation failure), threadGone / ThreadMenu archive & delete call forgetThread, and full-screen
// shell pages (DesignViewer, Office) open the push drawer via NavButton.
import { QueryClient, VueQueryPlugin } from "@tanstack/vue-query";
import { flushPromises, mount } from "@vue/test-utils";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { defineComponent, h } from "vue";
import { createMemoryHistory, createRouter, RouterView } from "vue-router";
import { keys } from "@/api/queries";
import type { DeliverableView, UserView } from "@/api/views";
import ThreadMenu from "@/components/app/ThreadMenu.vue";
import { boardTarget, resetBoardMemory, restoreLink } from "@/components/shell/lastBoard";
import { lastProject } from "@/components/shell/lastProject";
import ShellFrame from "@/components/shell/ShellFrame.vue";
import { recentThreads, rememberVisit, resetRecentMemory, visitedAt } from "@/lib/recentNav";
import Viewer from "@/pages/design/Viewer.vue";
import OfficeHeader from "@/pages/office/OfficeHeader.vue";
import ThreadRoute from "@/pages/ThreadRoute.vue";
import { makeRouter } from "@/router";
import { thread } from "./fixtures";

vi.mock("@/pages/Main.vue", () => ({ default: defineComponent({ setup: () => () => h("div") }) }));
vi.mock("@/pages/ThreadPage.vue", () => ({ default: defineComponent({ setup: () => () => h("div") }) }));

const ME: UserView = { id: "u1", email: "ann@example.com", display_name: "Ann", role: "admin" } as UserView;
const cleanups: (() => void)[] = [];

beforeEach(() => {
  localStorage.clear();
  document.cookie = "agent_teams_csrf=tok";
  resetBoardMemory();
  resetRecentMemory();
  lastProject.value = null;
});

afterEach(() => {
  cleanups.splice(0).forEach((fn) => fn());
  vi.restoreAllMocks();
  document.body.innerHTML = "";
});

describe("makeRouter afterEach: lastBoard + recentNav sync", { timeout: 30_000 }, () => {
  it("records lastBoard and recentNav together on navigation, and records neither when navigation fails", async () => {
    const qc = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity, retry: false } } });
    qc.setQueryData(keys.me, ME);
    const router = makeRouter(qc, createMemoryHistory());

    await router.push("/projects/p1/threads/12");
    expect(boardTarget("u1", "/projects/p1")).toBe("/projects/p1/threads/12");
    expect(visitedAt("u1").has("p1")).toBe(true);
    expect(recentThreads("u1").map((t) => `${t.pid}#${t.no}`)).toEqual(["p1#12"]);

    await router.push("/sessions/s2");
    expect([...visitedAt("u1").keys()]).toEqual(["s2", "p1"]);

    // Guard aborts navigation -> failure is truthy in afterEach -> neither lastBoard nor recentNav is touched
    const removeGuard = router.beforeEach((to) => (to.path.startsWith("/projects/p9") ? false : true));
    await router.push("/projects/p9/threads/88");
    removeGuard();

    expect(boardTarget("u1", "/projects/p9")).toBe("/projects/p9");
    expect(visitedAt("u1").has("p9")).toBe(false);
    expect(recentThreads("u1").map((t) => `${t.pid}#${t.no}`)).toEqual(["p1#12"]);
  });
});

describe("forgetThread on threadGone and ThreadMenu archive/delete", () => {
  it("evicts a deleted or archived thread from recentNav when ThreadRoute hits threadGone", async () => {
    const qc = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity, retry: false } } });
    qc.setQueryData(keys.me, ME);
    qc.setQueryData(keys.threads("p1"), [
      { no: 3, status: "running" },
      { no: 7, status: "archived" },
    ]);

    const router = createRouter({
      history: createMemoryHistory(),
      routes: [
        { path: "/projects/:pid", component: { render: () => h("p", "list") } },
        { path: "/projects/:pid/threads/:no", component: ThreadRoute },
      ],
    });
    router.afterEach((to, _from, failure) => {
      if (!failure) rememberVisit("u1", to.path);
    });

    rememberVisit("u1", "/projects/p1/threads/3");
    // Restoring deleted #5 and archived #7: afterEach records them, then threadGone forgets them and redirects
    for (const goneNo of [5, 7]) {
      await router.push(restoreLink(`/projects/p1/threads/${goneNo}`));
      const w = mount(RouterView, { global: { plugins: [[VueQueryPlugin, { queryClient: qc }], router] as never[] } });
      cleanups.push(() => w.unmount());
      await flushPromises();
      expect(router.currentRoute.value.fullPath).toBe("/projects/p1");
      expect(recentThreads("u1").some((t) => t.no === goneNo)).toBe(false);
    }
    expect(recentThreads("u1").map((t) => `${t.pid}#${t.no}`)).toEqual(["p1#3"]);
  });

  it("evicts the thread from recentNav when an active thread is archived after confirmation via ThreadMenu", async () => {
    const qc = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity, retry: false } } });
    qc.setQueryData(keys.me, ME);
    rememberVisit("u1", "/projects/p1/threads/12");
    expect(recentThreads("u1")).toHaveLength(1);

    vi.spyOn(globalThis, "fetch").mockImplementation(async () => new Response(JSON.stringify(thread(12, { status: "archived" })), { status: 200, headers: { "Content-Type": "application/json" } }));
    const router = createRouter({ history: createMemoryHistory(), routes: [{ path: "/:p(.*)*", component: { render: () => null } }] });
    await router.push("/projects/p1");

    const w = mount(ThreadMenu, {
      props: { thread: thread(12, { id: "t12", project_id: "p1", status: "running" }) },
      global: { plugins: [[VueQueryPlugin, { queryClient: qc }], router] as never[] },
      attachTo: document.body,
    });
    cleanups.push(() => w.unmount());

    await w.get("button[aria-label^=讨论串]").trigger("click");
    await vi.waitFor(() => expect(document.body.querySelector(".el-dropdown-menu__item")).not.toBeNull());
    [...document.body.querySelectorAll<HTMLElement>(".el-dropdown-menu__item")].find((el) => el.textContent?.includes("归档"))!.click();
    await flushPromises();

    // Active thread requires confirmation before archiving: still in recentNav until confirmed
    expect(recentThreads("u1")).toHaveLength(1);
    const confirmBtn = [...document.body.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent?.trim() === "归档")!;
    expect(confirmBtn).toBeDefined();
    confirmBtn.click();
    await flushPromises();
    expect(recentThreads("u1")).toEqual([]);
  });

  it("evicts the thread from recentNav and emits deleted when deleted via ThreadMenu", async () => {
    const qc = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity, retry: false } } });
    qc.setQueryData(keys.me, ME);
    rememberVisit("u1", "/projects/p1/threads/12");
    expect(recentThreads("u1")).toHaveLength(1);

    vi.spyOn(globalThis, "fetch").mockImplementation(async () => new Response("{}", { status: 200, headers: { "Content-Type": "application/json" } }));
    const router = createRouter({ history: createMemoryHistory(), routes: [{ path: "/:p(.*)*", component: { render: () => null } }] });
    await router.push("/projects/p1");

    const w = mount(ThreadMenu, {
      props: { thread: thread(12, { id: "t12", project_id: "p1", status: "done" }) },
      global: { plugins: [[VueQueryPlugin, { queryClient: qc }], router] as never[] },
      attachTo: document.body,
    });
    cleanups.push(() => w.unmount());

    await w.get("button[aria-label^=讨论串]").trigger("click");
    await vi.waitFor(() => expect(document.body.querySelector(".el-dropdown-menu__item")).not.toBeNull());
    [...document.body.querySelectorAll<HTMLElement>(".el-dropdown-menu__item")].find((el) => el.textContent?.includes("删除"))!.click();
    await flushPromises();

    // Delete always asks for confirmation first
    expect(recentThreads("u1")).toHaveLength(1);
    await vi.waitFor(() => expect(document.body.querySelector("[role=alertdialog] .el-button--danger")).not.toBeNull());
    const confirmBtn = [...document.body.querySelectorAll<HTMLButtonElement>("[role=alertdialog] .el-button--danger")].find((b) => b.textContent?.trim() === "删除")!;
    confirmBtn.click();
    await flushPromises();
    expect(recentThreads("u1")).toEqual([]);
    expect(w.emitted("deleted")).toHaveLength(1);
  });
});

describe("Full-screen shell pages (DesignViewer & Office) open the push drawer", () => {
  it("renders NavButton in Viewer and OfficeHeader and opens ShellFrame's drawer", async () => {
    const qc = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity, retry: false } } });
    vi.spyOn(globalThis, "fetch").mockImplementation(async () => new Response("{}", { status: 200, headers: { "Content-Type": "application/json" } }));

    const item: DeliverableView = {
      id: "d1",
      project_id: "p1",
      thread_no: 12,
      kind: "doc",
      title: "架构说明",
      url: "https://example.com/doc",
      detail: {},
      published_by: "dev-1",
      created_at: "2026-11-30T00:00:00Z",
      updated_at: "2026-11-30T00:00:00Z",
    };

    const router = createRouter({
      history: createMemoryHistory(),
      routes: [
        {
          path: "/",
          component: defineComponent(() => () => h(ShellFrame, null, { nav: () => h("div", "drawer-nav") })),
          children: [
            { path: "/projects/:pid/deliverables/:id", component: defineComponent(() => () => h(Viewer, { pid: "p1", item })) },
            { path: "/projects/:pid/office", component: defineComponent(() => () => h(OfficeHeader, { pid: "p1", name: "agent team", threads: [], focus: null, replaying: false })) },
            { path: "/:rest(.*)*", component: { render: () => null } },
          ],
        },
      ],
    });

    await router.push("/projects/p1/deliverables/d1");
    const w = mount(RouterView, { global: { plugins: [[VueQueryPlugin, { queryClient: qc }], router] as never[] }, attachTo: document.body });
    cleanups.push(() => w.unmount());
    await flushPromises();

    expect(w.get("[data-drawer]").attributes("aria-hidden")).toBe("true");
    await w.get("header button[aria-label=打开侧栏]").trigger("click");
    expect(w.get("[data-drawer]").attributes("aria-hidden")).toBe("false");

    // Navigating to Office closes drawer; OfficeHeader's NavButton opens it again
    await router.push("/projects/p1/office");
    await flushPromises();
    expect(w.get("[data-drawer]").attributes("aria-hidden")).toBe("true");
    await w.get("header button[aria-label=打开侧栏]").trigger("click");
    expect(w.get("[data-drawer]").attributes("aria-hidden")).toBe("false");
  });
});
