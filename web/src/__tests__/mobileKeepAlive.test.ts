// @vitest-environment jsdom
// Mobile navigation keep-alive, scroll memory, frozen route state and back-stack regressions (#81).
import { QueryClient, VueQueryPlugin } from "@tanstack/vue-query";
import { flushPromises, mount } from "@vue/test-utils";
import ElementPlus from "element-plus";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { defineComponent, h, KeepAlive, nextTick, onBeforeUnmount, onMounted, ref, watch } from "vue";
import { createMemoryHistory, createRouter, createWebHistory, RouterView } from "vue-router";
import { keys, useMessages } from "@/api/queries";
import Chat from "@/components/app/Chat.vue";
import ChatViewport from "@/components/app/outline/ChatViewport.vue";
import OutlineButton from "@/components/app/outline/OutlineButton.vue";
import { outlineOpen, setOutlineOpen } from "@/components/app/outline/state";
import { useChatScroll } from "@/components/app/useChatScroll";
import { provideActive } from "@/lib/active";
import { initPlatform } from "@/lib/platform";
import { onConversationJump, useJumpToMessage, type JumpTarget } from "@/lib/jump";
import { draftKey, readLocal, readScroll, resetDraftMemory, writeScroll } from "@/lib/persist";
import { resetScrollMemory, useScrollMemory } from "@/lib/scrollMemory";
import Main from "@/pages/Main.vue";
import MobileOverview from "@/pages/main/MobileOverview.vue";
import OverviewPane from "@/pages/main/OverviewPane.vue";
import PanelList from "@/pages/main/PanelList.vue";
import ThreadPage from "@/pages/ThreadPage.vue";
import ThreadRoute from "@/pages/ThreadRoute.vue";
import { message, resizeWindow, thread } from "./fixtures";

const json = (body: unknown) => new Response(JSON.stringify(body), { status: 200, headers: { "Content-Type": "application/json" } });
const status = { state: "idle", substate: "", bubble: "", bubble_kind: "", task_id: "", task_kind: "", tier: "", role: "", since: new Date().toISOString(), seq: 1 };
const employee = { id: "e0", name: "leader", tier: "coordinator", role: "coordinator", title: "项目统筹", runtime: "claude", node: { id: "n1", name: "rc", online: true }, look: null, status };
const project = {
  id: "p1", name: "agent team", description: "", context: "", repo: null, branch: "main", git_connection_id: null, pinned: false, archived: false, work_mode: "worktree",
  auto_approve: false, merge_policy: "pr", office_layout: "default", waiting: 0, icon: "", coordinator_pick: { agent: "", model: "", effort: "" }, lead_pick: { agent: "", model: "", effort: "" }, auto_resume: false,
  threads_active: 0, created_at: new Date().toISOString(), updated_at: new Date().toISOString(),
};
const t12 = thread(12, { id: "t12", title: "移动端保活" });
const t13 = thread(13, { id: "t13", title: "返回栈修复" });

function stubNarrowScreen(wide = false) {
  Object.defineProperty(window, "innerWidth", { configurable: true, value: wide ? 1440 : 390 });
  vi.stubGlobal("matchMedia", (q: string) => ({
    matches: q.includes("min-width") ? wide : !wide,
    addEventListener() {},
    removeEventListener() {},
  }));
  resizeWindow(wide ? 1440 : 390);
}

function stubApi(hangProject = false) {
  vi.spyOn(globalThis, "fetch").mockImplementation((input) => {
    const url = input instanceof Request ? input.url : String(input);
    if (hangProject && /\/api\/projects\/p1(\?|$)/.test(url)) return new Promise<Response>(() => {});
    if (url.includes("/coordinator")) return Promise.resolve(json({ conversation_id: "c0", employee, session_state: "active" }));
    if (/\/threads\/13(\?|$)|\/api\/threads\/t13(\?|$)/.test(url)) return Promise.resolve(json(t13));
    if (/\/threads\/12(\?|$)|\/api\/threads\/t12(\?|$)/.test(url)) return Promise.resolve(json(t12));
    if (url.includes("/threads")) return Promise.resolve(json([t12, t13]));
    if (url.includes("/messages")) return Promise.resolve(json({ items: [], next_cursor: null }));
    if (url.includes("/turns")) return Promise.resolve(json([]));
    if (url.includes("/questions")) return Promise.resolve(json([]));
    if (url.includes("/waiting")) return Promise.resolve(json({ questions: [], reviews: [] }));
    if (url.includes("/deliverables")) return Promise.resolve(json({ items: [], storage_bytes: 0 }));
    if (url.includes("/schedules")) return Promise.resolve(json([]));
    if (url.includes("/voice/config")) return Promise.resolve(json({ enabled: false, transport: "relay", languages: [] }));
    if (url.includes("/model")) return Promise.resolve(json({ model: "claude-opus-5-5" }));
    if (url.includes("/api/me")) return Promise.resolve(json({ id: "u1", email: "a@b.c", display_name: "liu", role: "admin", active: true, max_nodes: null }));
    if (url.includes("/api/projects/p1")) return Promise.resolve(json(project));
    if (url.includes("/api/projects")) return Promise.resolve(json([project]));
    return Promise.resolve(json({}));
  });
}

beforeEach(() => {
  localStorage.clear();
  resetDraftMemory();
  resetScrollMemory();
  stubNarrowScreen(false);
});

afterEach(() => {
  vi.useRealTimers();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  document.body.innerHTML = "";
});

describe("mobile ThreadRoute keep-alive & overview sheet", () => {
  it("entering a thread and returning on narrow screens keeps Main and MobileOverview mounted (no SidePanel)", async () => {
    stubApi();
    const counts = { mainMount: 0, mainUnmount: 0, overviewMount: 0, overviewUnmount: 0, listMount: 0 };
    const origMainSetup = Main.setup!;
    const origOverviewSetup = MobileOverview.setup!;
    const origListSetup = PanelList.setup!;
    Main.setup = (props, ctx) => {
      onMounted(() => counts.mainMount++);
      onBeforeUnmount(() => counts.mainUnmount++);
      return origMainSetup(props, ctx);
    };
    MobileOverview.setup = (props, ctx) => {
      onMounted(() => counts.overviewMount++);
      onBeforeUnmount(() => counts.overviewUnmount++);
      return origOverviewSetup(props, ctx);
    };
    PanelList.setup = (props, ctx) => {
      onMounted(() => counts.listMount++);
      return origListSetup(props, ctx);
    };

    try {
      const router = createRouter({
        history: createMemoryHistory(),
        routes: [
          { path: "/projects/:pid", component: ThreadRoute },
          { path: "/projects/:pid/threads/:no", component: ThreadRoute },
          { path: "/:p(.*)*", component: { render: () => null } },
        ],
      });
      await router.push("/projects/p1?sheet=threads");
      const qc = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: 60_000 } } });
      const w = mount(RouterView, { global: { plugins: [[VueQueryPlugin, { queryClient: qc }], router, ElementPlus] as never[] }, attachTo: document.body });
      for (let i = 0; i < 6; i++) await flushPromises();

      // Narrow screen mounts MobileOverview's PanelList only (desktop SidePanel is not mounted).
      expect(w.find("aside[aria-label=任务]").exists()).toBe(false);
      expect(counts).toEqual({ mainMount: 1, mainUnmount: 0, overviewMount: 1, overviewUnmount: 0, listMount: 1 });

      // Scroll the mobile list before entering a thread.
      const listScroller = () => document.querySelector<HTMLElement>('section[aria-label="项目概览"] .overflow-y-auto')!;
      const scroller = listScroller();
      scroller.scrollTop = 280;
      scroller.dispatchEvent(new Event("scroll"));

      // Enter thread #12 -> Main & MobileOverview stay mounted (frozen sheet, closed while hidden), ThreadPage renders #12.
      await router.push("/projects/p1/threads/12");
      for (let i = 0; i < 6; i++) await flushPromises();
      expect(counts).toEqual({ mainMount: 1, mainUnmount: 0, overviewMount: 1, overviewUnmount: 0, listMount: 1 });
      await vi.waitFor(() => expect(document.querySelector('section[aria-label="项目概览"]')).toBeNull());
      expect(w.text()).toContain("#12");
      expect(w.text()).toContain("移动端保活");

      // While Main is hidden, Alt+ArrowDown must NOT fire PanelList's keydown handler to jump threads.
      window.dispatchEvent(new KeyboardEvent("keydown", { key: "ArrowDown", altKey: true, bubbles: true, cancelable: true }));
      await flushPromises();
      expect(router.currentRoute.value.fullPath).toBe("/projects/p1/threads/12");

      // Return via router.back() -> Main & MobileOverview still mounted once, the sheet opens again with the list's
      // scrollTop restored (scroll memory), ThreadPage kept alive without rendering "找不到".
      router.back();
      await vi.waitFor(() => expect(router.currentRoute.value.fullPath).toBe("/projects/p1?sheet=threads"));
      for (let i = 0; i < 4; i++) await flushPromises();
      expect(counts).toEqual({ mainMount: 1, mainUnmount: 0, overviewMount: 1, overviewUnmount: 0, listMount: 2 });
      await vi.waitFor(() => expect(listScroller().scrollTop).toBe(280));
      expect(w.text()).not.toContain("找不到任务");

      w.unmount();
    } finally {
      Main.setup = origMainSetup;
      MobileOverview.setup = origOverviewSetup;
      PanelList.setup = origListSetup;
    }
  }, 20_000);

  it("OverviewPane keeps visited tabs mounted with useMountOnce + v-show", async () => {
    stubApi();
    let listMounts = 0;
    const origListSetup = PanelList.setup!;
    PanelList.setup = (props, ctx) => {
      onMounted(() => listMounts++);
      return origListSetup(props, ctx);
    };
    try {
      const router = createRouter({ history: createMemoryHistory(), routes: [{ path: "/:p(.*)*", component: { render: () => null } }] });
      const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
      const w = mount(OverviewPane, {
        props: { pid: "p1", tab: "threads", variant: "sheet" },
        global: { plugins: [[VueQueryPlugin, { queryClient: qc }], router, ElementPlus] as never[] },
        attachTo: document.body,
      });
      await flushPromises();
      expect(listMounts).toBe(1);
      await w.setProps({ tab: "library" });
      await flushPromises();
      await w.setProps({ tab: "schedules" });
      await flushPromises();
      await w.setProps({ tab: "threads" });
      await flushPromises();
      expect(listMounts).toBe(1);
      w.unmount();
    } finally {
      PanelList.setup = origListSetup;
    }
  });

  it("a short landscape iPhone (874×402) is one column: NavBar's overview button opens the overview sheet", async () => {
    stubApi();
    initPlatform({ navigator: { userAgent: "Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X)", maxTouchPoints: 5 }, matchMedia: () => ({ matches: false }), document } as unknown as Window);
    Object.defineProperty(window, "innerWidth", { configurable: true, value: 874 });
    Object.defineProperty(window, "innerHeight", { configurable: true, value: 402 });
    vi.stubGlobal("matchMedia", (q: string) => ({ matches: q.includes("min-width") ? Number(/(\d+)px/.exec(q)?.[1]) <= 874 : Number(/(\d+)px/.exec(q)?.[1]) >= 874, addEventListener() {}, removeEventListener() {} }));
    window.dispatchEvent(new Event("resize"));
    try {
      const router = createRouter({ history: createMemoryHistory(), routes: [{ path: "/projects/:pid", component: Main }, { path: "/:p(.*)*", component: { render: () => null } }] });
      await router.push("/projects/p1");
      const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
      const w = mount(RouterView, { global: { plugins: [[VueQueryPlugin, { queryClient: qc }], router, ElementPlus] as never[] }, attachTo: document.body });
      for (let i = 0; i < 5; i++) await flushPromises();
      expect(w.find("[data-desktop-header]").exists()).toBe(false);
      await w.get("[data-mobile-topbar] [data-overview-button]").trigger("click");
      await vi.waitFor(() => expect(router.currentRoute.value.fullPath).toBe("/projects/p1?sheet=threads"));
      await vi.waitFor(() => expect(document.querySelector('section[aria-label="项目概览"] [role=tablist]')).not.toBeNull());
      w.unmount();
    } finally {
      initPlatform({ navigator: { userAgent: "jsdom", maxTouchPoints: 0 }, matchMedia: () => ({ matches: false }), document } as unknown as Window);
      Object.defineProperty(window, "innerHeight", { configurable: true, value: 768 });
      stubNarrowScreen(false);
      window.dispatchEvent(new Event("resize"));
    }
  }, 20_000);

  it("opening MobileOverview pushes history, switching tabs replaces, and ✕ uses goBack", async () => {
    stubApi();
    window.history.replaceState(null, "", "/");
    const router = createRouter({
      history: createWebHistory(),
      routes: [
        { path: "/projects/:pid", component: Main },
        { path: "/:p(.*)*", component: { render: () => null } },
      ],
    });
    await router.push("/projects/p1");
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const w = mount(RouterView, { global: { plugins: [[VueQueryPlugin, { queryClient: qc }], router, ElementPlus] as never[] }, attachTo: document.body });
    for (let i = 0; i < 5; i++) await flushPromises();

    const lenBefore = window.history.length;
    // Open overview from coordinator -> push (+1)
    await w.get("[data-overview-button]").trigger("click");
    await vi.waitFor(() => expect(router.currentRoute.value.fullPath).toBe("/projects/p1?sheet=threads"));
    expect(window.history.length).toBe(lenBefore + 1);

    // Switch tab inside overview -> replace (+0)
    const tabs = [...document.querySelectorAll<HTMLElement>('section[aria-label="项目概览"] [role="tab"]')];
    tabs[1].click();
    await vi.waitFor(() => expect(router.currentRoute.value.fullPath).toBe("/projects/p1?sheet=library"));
    expect(window.history.length).toBe(lenBefore + 1);

    // Close overview via ✕ -> goBackIf pops back to /projects/p1
    document.querySelector<HTMLElement>('section[aria-label="项目概览"] button[aria-label="关闭"]')!.click();
    await vi.waitFor(() => expect(router.currentRoute.value.fullPath).toBe("/projects/p1"));
    expect(window.history.length).toBe(lenBefore + 1);
    w.unmount();
  }, 20_000);

  it("direct thread deep-link on narrow screens defers mounting Main until the user returns to the board", async () => {
    stubApi();
    let mainMounts = 0;
    const origMainSetup = Main.setup!;
    Main.setup = (props, ctx) => {
      onMounted(() => mainMounts++);
      return origMainSetup(props, ctx);
    };
    try {
      const router = createRouter({
        history: createMemoryHistory(),
        routes: [
          { path: "/projects/:pid", component: ThreadRoute },
          { path: "/projects/:pid/threads/:no", component: ThreadRoute },
          { path: "/:p(.*)*", component: { render: () => null } },
        ],
      });
      await router.replace("/projects/p1/threads/12");
      const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
      const w = mount(RouterView, { global: { plugins: [[VueQueryPlugin, { queryClient: qc }], router, ElementPlus] as never[] }, attachTo: document.body });
      for (let i = 0; i < 5; i++) await flushPromises();
      expect(w.text()).toContain("#12");
      expect(w.text()).toContain("移动端保活");
      expect(mainMounts).toBe(0);

      await w.get("[data-overview-button]").trigger("click");
      await vi.waitFor(() => expect(router.currentRoute.value.fullPath).toBe("/projects/p1?sheet=threads"));
      for (let i = 0; i < 4; i++) await flushPromises();
      expect(mainMounts).toBe(1);
      w.unmount();
    } finally {
      Main.setup = origMainSetup;
    }
  }, 20_000);
});

describe("ThreadPage KeepAlive safety, non-blocking Loading, and ‹ back stack", () => {
  it("kept-alive ThreadPage never renders '找不到任务' when route leaves, flushes drafts on deactivate, and does not block on project", async () => {
    stubApi(true); // /api/projects/p1 never resolves!
    const router = createRouter({
      history: createMemoryHistory(),
      routes: [
        { path: "/projects/:pid/threads/:no", component: ThreadPage },
        { path: "/projects", component: defineComponent({ render: () => h("div", "projects-index") }) },
      ],
    });
    await router.push("/projects/p1/threads/12");
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const Shell = defineComponent({
      setup() {
        return () => h(RouterView, null, { default: ({ Component }: { Component: unknown }) => h(KeepAlive, null, [Component ? h(Component as never) : null]) });
      },
    });
    const w = mount(Shell, { global: { plugins: [[VueQueryPlugin, { queryClient: qc }], router, ElementPlus] as never[] }, attachTo: document.body });
    for (let i = 0; i < 6; i++) await flushPromises();

    // Renders immediately even though /api/projects/p1 is still pending (capsule shows #12, overview shows title).
    expect(w.find('[role="status"][aria-label="加载中"]').exists()).toBe(false);
    expect(w.text()).toContain("#12");
    expect(w.text()).toContain("移动端保活");

    // Unfold "和组长直接说", type a draft without waiting for the 250 ms debounce, then navigate away to /projects.
    await w.get("[data-open-chat]").trigger("click");
    await flushPromises();
    vi.useFakeTimers();
    const k = draftKey("u1", "p1", "t12")!;
    await w.get("textarea").setValue("未满防抖期的草稿");
    expect(readLocal(k)).toBeNull();

    await router.push("/projects");
    await flushPromises();
    expect(w.text()).toContain("projects-index");
    expect(w.text()).not.toContain("找不到任务");
    // Deactivating ThreadPage flushed the pending draft to localStorage immediately.
    expect(JSON.parse(readLocal(k)!).t).toBe("未满防抖期的草稿");

    // Navigate back -> re-activates cached ThreadPage intact.
    vi.useRealTimers();
    await router.push("/projects/p1/threads/12");
    await flushPromises();
    expect(w.text()).toContain("#12 移动端保活");
    expect(w.text()).not.toContain("找不到任务");
    window.localStorage.removeItem("at:task-chat-open");
    w.unmount();
  }, 20_000);

  it("clicking ‹ in ThreadPage goes back without growing history.length (in-app and direct entry)", async () => {
    stubApi();
    // 1. In-app navigation: /projects/p1?sheet=threads -> /projects/p1/threads/12 -> click ‹
    window.history.replaceState(null, "", "/");
    const router = createRouter({
      history: createWebHistory(),
      routes: [
        { path: "/projects/:pid", component: defineComponent({ render: () => h("div", "list-page") }) },
        { path: "/projects/:pid/threads/:no", component: ThreadPage },
      ],
    });
    await router.push("/projects/p1?sheet=threads");
    await router.push("/projects/p1/threads/12");
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const w = mount(RouterView, { global: { plugins: [[VueQueryPlugin, { queryClient: qc }], router, ElementPlus] as never[] } });
    for (let i = 0; i < 6; i++) await flushPromises();

    const lenInApp = window.history.length;
    await w.get("[data-overview-button]").trigger("click");
    await vi.waitFor(() => expect(router.currentRoute.value.fullPath).toBe("/projects/p1?sheet=threads"));
    expect(window.history.length).toBe(lenInApp);
    w.unmount();

    // 2. Direct deep-link entry (no in-app back entry): replaces with /projects/p1?sheet=threads, history.length unchanged
    window.history.replaceState(null, "", "/projects/p1/threads/12");
    const directRouter = createRouter({
      history: createWebHistory(),
      routes: [
        { path: "/projects/:pid", component: defineComponent({ render: () => h("div", "list-page") }) },
        { path: "/projects/:pid/threads/:no", component: ThreadPage },
        { path: "/:p(.*)*", component: { render: () => null } },
      ],
    });
    await directRouter.replace("/projects/p1/threads/12");
    const w2 = mount(RouterView, { global: { plugins: [[VueQueryPlugin, { queryClient: qc }], directRouter, ElementPlus] as never[] } });
    for (let i = 0; i < 6; i++) await flushPromises();
    const lenDirect = window.history.length;
    await w2.get("[data-overview-button]").trigger("click");
    await vi.waitFor(() => expect(directRouter.currentRoute.value.fullPath).toBe("/projects/p1?sheet=threads"));
    expect(window.history.length).toBe(lenDirect);
    w2.unmount();
  }, 20_000);

  it("lastBoard restore from another project and sibling thread navigation keep ‹ and ✕ inside the current project", async () => {
    stubApi();
    window.history.replaceState(null, "", "/");
    const router = createRouter({
      history: createWebHistory(),
      routes: [
        { path: "/projects/:pid", component: ThreadRoute },
        { path: "/projects/:pid/threads/:no", component: ThreadRoute },
        { path: "/:p(.*)*", component: { render: () => null } },
      ],
    });
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });

    // 1. From /projects/p2 -> lastBoard lands on /projects/p1/threads/12: ‹ stays in p1 (?sheet=threads), not back to p2.
    await router.push("/projects/p2");
    await router.push("/projects/p1/threads/12");
    const w = mount(RouterView, { global: { plugins: [[VueQueryPlugin, { queryClient: qc }], router, ElementPlus] as never[] }, attachTo: document.body });
    for (let i = 0; i < 6; i++) await flushPromises();

    const len1 = window.history.length;
    await w.get("[data-overview-button]").trigger("click");
    await vi.waitFor(() => expect(router.currentRoute.value.fullPath).toBe("/projects/p1?sheet=threads"));
    expect(window.history.length).toBe(len1);

    // 2. Now history.state.back is still /projects/p2 while viewing /projects/p1?sheet=threads: ✕ stays in /projects/p1 (coordinator chat), not p2!
    for (let i = 0; i < 4; i++) await flushPromises();
    document.querySelector<HTMLElement>('section[aria-label="项目概览"] button[aria-label="关闭"]')!.click();
    await vi.waitFor(() => expect(router.currentRoute.value.fullPath).toBe("/projects/p1"));
    expect(window.history.length).toBe(len1);

    // 3. From list (/projects/p1?sheet=threads) -> #12 -> next thread #13: clicking ‹ in #13 goes to the list, not back to #12.
    await router.push("/projects/p1?sheet=threads");
    await router.push("/projects/p1/threads/12");
    await router.push("/projects/p1/threads/13");
    for (let i = 0; i < 6; i++) await flushPromises();
    expect(w.text()).toContain("#13 返回栈修复");
    const len3 = window.history.length;
    // #12 stays alive (hidden) next to #13: use the shown thread's header.
    const bar13 = w.findAll("[data-mobile-topbar]").find((b) => b.text().includes("#13"))!;
    await bar13.get("[data-overview-button]").trigger("click");
    await vi.waitFor(() => expect(router.currentRoute.value.fullPath).toBe("/projects/p1?sheet=threads"));
    expect(window.history.length).toBe(len3);

    w.unmount();
  }, 20_000);
});

describe("useScrollMemory & useChatScroll KeepAlive/unmount persistence", () => {
  it("useScrollMemory restores scrollTop across remounts and ignores hidden scroll events", async () => {
    const Pane = defineComponent({
      props: { pid: { type: String, required: true }, active: { type: Boolean, default: true } },
      setup(p) {
        const el = ref<HTMLElement | null>(null);
        useScrollMemory(() => `pane:${p.pid}`, el, () => p.active);
        return () => h("div", { ref: el, "data-pane": "" });
      },
    });
    const w1 = mount(Pane, { props: { pid: "p1", active: true } });
    await nextTick();
    const el1 = w1.get("[data-pane]").element as HTMLElement;
    el1.scrollTop = 340;
    el1.dispatchEvent(new Event("scroll"));

    // Hidden scroll event (e.g. display:none clamping to 0) must not clobber saved offset.
    await w1.setProps({ active: false });
    el1.scrollTop = 0;
    el1.dispatchEvent(new Event("scroll"));
    w1.unmount();

    const w2 = mount(Pane, { props: { pid: "p1", active: true } });
    await nextTick();
    expect((w2.get("[data-pane]").element as HTMLElement).scrollTop).toBe(340);
    w2.unmount();
  });

  it("useChatScroll flushes pending scroll on unmount/deactivate and re-applies scrollTop on KeepAlive re-activation", async () => {
    const ChatBox = defineComponent({
      setup() {
        const end = ref<HTMLElement | null>(null);
        useChatScroll(() => "c_keep", end, () => 10, () => true);
        return () => h("div", { style: "overflow-y: auto", "data-box": "" }, [h("div", { ref: end })]);
      },
    });
    const show = ref(true);
    const Host = defineComponent({
      setup: () => () => h(KeepAlive, null, [show.value ? h(ChatBox, { key: "k" }) : null]),
    });

    vi.useFakeTimers();
    const w = mount(Host, { attachTo: document.body });
    await nextTick();
    await nextTick();

    const box = w.get("[data-box]").element as HTMLElement;
    Object.defineProperty(box, "scrollHeight", { configurable: true, value: 1200 });
    Object.defineProperty(box, "clientHeight", { configurable: true, value: 400 });
    box.scrollTop = 500; // max = 800 -> fromBottom = 300 (> FOLLOW_PX)
    box.dispatchEvent(new Event("scroll"));
    // Before 200ms debounce fires, nothing in localStorage yet:
    expect(readScroll("c_keep")).toBeNull();

    // Deactivate immediately (< 200ms) -> flushes { fromBottom: 300 } and detaches DOM
    show.value = false;
    await nextTick();
    expect(readScroll("c_keep")).toEqual({ fromBottom: 300 });

    // Browser resets detached element's scrollTop to 0; re-activating must restore scrollTop = 500!
    box.scrollTop = 0;
    show.value = true;
    await nextTick();
    await nextTick();
    expect(box.scrollTop).toBe(500);

    w.unmount();
  });

  it("useJumpToMessage is not overwritten by useChatScroll follow/restore (during paging or re-activation)", async () => {
    const newer = [message("20", { role: "user", content: "u20", created_at: "2026-11-14T11:00:00Z" }), message("21", { created_at: "2026-11-14T11:01:00Z" })];
    const older = [message("10", { role: "user", content: "u10", created_at: "2026-11-14T10:00:00Z" }), message("11", { created_at: "2026-11-14T10:01:00Z" })];
    vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
      const req = input instanceof Request ? input : new Request(String(input));
      const url = new URL(req.url, "http://x");
      if (url.pathname.endsWith("/messages")) {
        const before = url.searchParams.get("before");
        return Response.json(before ? { items: older, next_cursor: null } : { items: newer, next_cursor: "20" });
      }
      return Response.json([]);
    });

    // Previously at bottom (null -> following = true). Paging older messages for jump must not yank scroll back to end.
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    qc.setQueryData(keys.turns("c_jump"), [
      { id: 10, created_at: "2026-11-14T10:00:00Z", preview: "u10", attachments: 0, interrupt: false, reply_preview: "" },
      { id: 20, created_at: "2026-11-14T11:00:00Z", preview: "u20", attachments: 0, interrupt: false, reply_preview: "" },
    ]);
    const active = ref(true);
    let jump!: (t: JumpTarget) => Promise<boolean>;
    const Pane = defineComponent({
      setup() {
        provideActive(active);
        jump = useJumpToMessage("c_jump").jump;
        return () => h(ChatViewport, { cid: "c_jump" }, { default: () => h(Chat as never, { cid: "c_jump" }) });
      },
    });
    const router = createRouter({ history: createMemoryHistory(), routes: [{ path: "/:p(.*)*", component: { render: () => null } }] });
    const w = mount(Pane, { global: { plugins: [[VueQueryPlugin, { queryClient: qc }], router] as never[] }, attachTo: document.body });
    await flushPromises();

    const box = w.get("[data-chat-scroll]").element as HTMLElement;
    Object.defineProperty(box, "scrollHeight", { configurable: true, value: 2000 });
    Object.defineProperty(box, "clientHeight", { configurable: true, value: 400 });
    box.scrollTop = 1600;
    const endFollows: number[] = [];
    vi.spyOn(Element.prototype, "scrollIntoView").mockImplementation(function (this: HTMLElement) {
      if (this.id === "msg-10") box.scrollTop = 200;
      else if (this.id === "msg-20") box.scrollTop = 320;
      else endFollows.push(1);
    });

    expect(await jump({ message: 10 })).toBe(true);
    await flushPromises();
    expect(endFollows).toEqual([]);
    expect(box.scrollTop).toBe(200);
    expect(readScroll("c_jump")).toEqual({ fromBottom: 1400 });

    // Deactivate (v-show hidden) and re-activate simultaneously with another jump (?msg=20): restore must not overwrite jump!
    active.value = false;
    await nextTick();
    writeScroll("c_jump", { fromBottom: 500 }); // stale stored offset (scrollTop 1100)
    box.scrollTop = 0;
    active.value = true;
    const jumping = jump({ message: 20 });
    expect(await jumping).toBe(true);
    await flushPromises();
    expect(box.scrollTop).toBe(320);
    expect(readScroll("c_jump")).toEqual({ fromBottom: 1280 });

    w.unmount();
  });

  it("falls back to restore() and follow() when an initial ?msg= jump misses or fails to load", async () => {
    const newer = [message("20", { role: "user", content: "u20", created_at: "2026-11-14T11:00:00Z" })];
    let failOlder = false;
    const requestedPages: string[] = [];
    vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
      const req = input instanceof Request ? input : new Request(String(input));
      const url = new URL(req.url, "http://x");
      if (url.pathname.endsWith("/messages")) {
        const before = url.searchParams.get("before");
        requestedPages.push(before ?? "");
        if (before && failOlder) return new Response("boom", { status: 500 });
        return Response.json(before ? { items: [], next_cursor: null } : { items: newer, next_cursor: "20" });
      }
      return Response.json([]);
    });

    const router = createRouter({ history: createMemoryHistory(), routes: [{ path: "/:p(.*)*", component: { render: () => null } }] });

    // Mirrors CoordinatorChat.vue: pre-flush watch starts jump() as soon as messages.isLoading turns false,
    // so isJumping(cid) is true when useChatScroll's post-flush watch runs restore()/follow().
    function makeJumpOnReadyPane(cid: string) {
      let settled: Promise<boolean> | undefined;
      const Pane = defineComponent({
        setup() {
          const messages = useMessages(cid);
          const { jump } = useJumpToMessage(cid);
          watch(
            () => messages.isLoading.value,
            (loading) => {
              if (!loading && !settled) settled = jump({ message: 999 });
            },
            { immediate: true },
          );
          return () => h(ChatViewport, { cid }, { default: () => h(Chat as never, { cid }) });
        },
      });
      return { Pane, result: () => settled };
    }

    // 1. Saved scroll position exists & older page exhausted without finding ?msg=999: onMiss restores saved offset.
    writeScroll("c_miss_saved", { fromBottom: 500 });
    const qc1 = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const p1 = makeJumpOnReadyPane("c_miss_saved");
    const w1 = mount(p1.Pane, { global: { plugins: [[VueQueryPlugin, { queryClient: qc1 }], router] as never[] }, attachTo: document.body });
    const box1 = w1.get("[data-chat-scroll]").element as HTMLElement;
    Object.defineProperty(box1, "scrollHeight", { configurable: true, value: 2000 });
    Object.defineProperty(box1, "clientHeight", { configurable: true, value: 400 });
    await flushPromises();
    expect(await p1.result()).toBe(false);
    await flushPromises();
    expect(requestedPages).toEqual(["", "20"]);
    expect(box1.scrollTop).toBe(1100); // 2000 - 400 - 500 = 1100
    w1.unmount();

    // 2. No saved scroll & older page fetch fails (HTTP 500): onMiss falls back to bottom and calls follow() (scrollIntoView end).
    failOlder = true;
    requestedPages.length = 0;
    const endScrolls: ScrollIntoViewOptions[] = [];
    vi.spyOn(Element.prototype, "scrollIntoView").mockImplementation((opts) => {
      if (opts && typeof opts === "object") endScrolls.push(opts);
    });
    const qc2 = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const p2 = makeJumpOnReadyPane("c_miss_bottom");
    const w2 = mount(p2.Pane, { global: { plugins: [[VueQueryPlugin, { queryClient: qc2 }], router] as never[] }, attachTo: document.body });
    const box2 = w2.get("[data-chat-scroll]").element as HTMLElement;
    Object.defineProperty(box2, "scrollHeight", { configurable: true, value: 1800 });
    Object.defineProperty(box2, "clientHeight", { configurable: true, value: 400 });
    await flushPromises();
    expect(await p2.result()).toBe(false);
    await flushPromises();
    expect(requestedPages).toEqual(["", "20"]);
    expect(box2.scrollTop).toBe(1400); // max = 1800 - 400 = 1400
    expect(endScrolls).toContainEqual({ block: "end" });
    w2.unmount();
  });

  it("onScopeDispose fires onMiss once only when unmounted mid-jump, never after a settled hit or miss", async () => {
    const newer = [message("20", { role: "user", content: "u20", created_at: "2026-11-14T11:00:00Z" })];
    let releaseOlder: (() => void) | null = null;
    vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
      const req = input instanceof Request ? input : new Request(String(input));
      const url = new URL(req.url, "http://x");
      if (url.pathname.endsWith("/messages")) {
        const before = url.searchParams.get("before");
        if (before && releaseOlder) await new Promise<void>((r) => (releaseOlder = r));
        return Response.json(before ? { items: [], next_cursor: null } : { items: newer, next_cursor: "20" });
      }
      return Response.json([]);
    });

    const router = createRouter({ history: createMemoryHistory(), routes: [{ path: "/:p(.*)*", component: { render: () => null } }] });
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const showCaller = ref(true);
    let trigger!: (t: JumpTarget) => Promise<boolean>;
    const Caller = defineComponent({
      setup() {
        trigger = useJumpToMessage("c_dispose").jump;
        return () => h("span");
      },
    });
    const Host = defineComponent({
      setup: () => () => h("div", [h(Chat as never, { cid: "c_dispose" }), showCaller.value ? h(Caller) : null]),
    });

    let hits = 0;
    let misses = 0;
    const stop = onConversationJump(
      "c_dispose",
      () => hits++,
      () => misses++,
    );

    const w = mount(Host, { global: { plugins: [[VueQueryPlugin, { queryClient: qc }], router] as never[] }, attachTo: document.body });
    await flushPromises();

    // 1. Settled hit (#msg-20) followed by caller unmount -> 1 hit, 0 miss.
    expect(await trigger({ message: 20 })).toBe(true);
    expect([hits, misses]).toEqual([1, 0]);
    showCaller.value = false;
    await nextTick();
    expect([hits, misses]).toEqual([1, 0]);

    // 2. Settled miss (#msg-999) followed by caller unmount -> miss fires once, not a second time on unmount.
    showCaller.value = true;
    await nextTick();
    expect(await trigger({ message: 999 })).toBe(false);
    expect([hits, misses]).toEqual([1, 1]);
    showCaller.value = false;
    await nextTick();
    expect([hits, misses]).toEqual([1, 1]);

    // 3. Unmounting caller mid-paging -> fires onMiss once immediately, and not again when fetch resolves.
    qc.removeQueries({ queryKey: keys.messages("c_dispose") });
    showCaller.value = true;
    await nextTick();
    await flushPromises();
    releaseOlder = () => {};
    const mid = trigger({ message: 888 });
    await flushPromises();
    expect([hits, misses]).toEqual([1, 1]); // still paging
    showCaller.value = false;
    await nextTick();
    expect([hits, misses]).toEqual([1, 2]); // aborted -> fired once
    releaseOlder();
    expect(await mid).toBe(false);
    await flushPromises();
    expect([hits, misses]).toEqual([1, 2]); // no duplicate miss

    stop();
    w.unmount();
  });

  it("ChatViewport, ChatRail and OutlineButton stop listeners and close outline when subtree deactivates", async () => {
    stubNarrowScreen(true); // desktop width -> mounts ChatRail and header popover OutlineButton
    const observers = new Set<FakeResizeObserver>();
    class FakeResizeObserver {
      targets = new Set<Element>();
      observe(el: Element) {
        this.targets.add(el);
        observers.add(this);
      }
      disconnect() {
        this.targets.clear();
        observers.delete(this);
      }
      unobserve(el: Element) {
        this.targets.delete(el);
      }
    }
    const activeObservers = () => observers.size;
    vi.stubGlobal("ResizeObserver", FakeResizeObserver);

    const qc = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: 60_000 } } });
    qc.setQueryData(keys.turns("c_act"), [{ id: 1, created_at: "2026-11-14T10:00:00Z", preview: "turn 1", attachments: 0, interrupt: false, reply_preview: "" }]);
    qc.setQueryData(keys.messages("c_act"), { pages: [{ items: [], next_cursor: null }], pageParams: [undefined] });
    qc.setQueryData(keys.questions("c_act"), []);

    const active = ref(true);
    const Host = defineComponent({
      setup() {
        provideActive(active);
        return () => h("div", [h(OutlineButton, { cid: "c_act", place: "header" }), h(ChatViewport, { cid: "c_act" }, { default: () => h("div", "body") })]);
      },
    });
    const w = mount(Host, { global: { plugins: [[VueQueryPlugin, { queryClient: qc }], ElementPlus] as never[] }, attachTo: document.body });
    await flushPromises();

    const box = w.get("[data-chat-scroll]").element as HTMLElement;
    const removeSpy = vi.spyOn(box, "removeEventListener");
    const addSpy = vi.spyOn(box, "addEventListener");
    expect(activeObservers()).toBeGreaterThan(0);

    // Open outline & hover a ChatRail tick to open peek card.
    setOutlineOpen("c_act", true);
    const rail = w.get("[data-chat-rail]").element as HTMLElement;
    Object.defineProperty(rail, "clientHeight", { configurable: true, value: 300 });
    // Re-trigger active to measure non-zero rail height so ticks render:
    active.value = false;
    await nextTick();
    expect(outlineOpen("c_act")).toBe(false);
    expect(activeObservers()).toBe(0);
    expect(removeSpy).toHaveBeenCalledWith("scroll", expect.any(Function));

    active.value = true;
    await flushPromises();
    expect(addSpy).toHaveBeenCalledWith("scroll", expect.any(Function), { passive: true });
    expect(activeObservers()).toBeGreaterThan(0);
    await w.get("[data-chat-rail] button").trigger("mouseenter");
    expect(w.find("[data-rail-peek]").exists()).toBe(true);

    // Deactivating again clears the rail peek card and stops all observers.
    setOutlineOpen("c_act", true);
    active.value = false;
    await nextTick();
    expect(w.find("[data-rail-peek]").exists()).toBe(false);
    expect(outlineOpen("c_act")).toBe(false);
    expect(activeObservers()).toBe(0);

    w.unmount();
  });
});
