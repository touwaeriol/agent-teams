// @vitest-environment jsdom
// The main board's thread panel: one width for the list and an open thread; dragged to the
// widest it leaves a clickable strip of the coordinator chat (made inert while squeezed).
import { QueryClient, VueQueryPlugin } from "@tanstack/vue-query";
import { flushPromises, mount } from "@vue/test-utils";
import ElementPlus from "element-plus";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { defineComponent } from "vue";
import { createMemoryHistory, createRouter } from "vue-router";
import { useColumnTab, type OverviewTab } from "@/lib/overviewTab";
import { COORDINATOR_COMPACT, COORDINATOR_PEEK, PANEL_DEFAULT, panelKey } from "@/lib/panelWidth";
import { trackPane } from "@/lib/layout";
import Main from "@/pages/Main.vue";
import { thread } from "./fixtures";

const json = (body: unknown) => new Response(JSON.stringify(body), { status: 200, headers: { "Content-Type": "application/json" } });
const status = { state: "idle", substate: "", bubble: "", bubble_kind: "", task_id: "", task_kind: "", tier: "", role: "", since: new Date().toISOString(), seq: 1 };
const employee = { id: "e0", name: "leader", tier: "coordinator", role: "coordinator", title: "项目统筹", runtime: "claude", node: { id: "n1", name: "rc", online: true }, look: null, status };
const project = {
  id: "p1", name: "agent team", description: "", context: "", repo: null, branch: "main", git_connection_id: null, pinned: false, archived: false, work_mode: "worktree",
  auto_approve: false, merge_policy: "pr", office_layout: "default", waiting: 0, icon: "", coordinator_pick: { agent: "", model: "", effort: "" }, lead_pick: { agent: "", model: "", effort: "" }, auto_resume: false,
  threads_active: 0, created_at: new Date().toISOString(), updated_at: new Date().toISOString(),
};
const t12 = thread(12, { title: "员工通信" });
/** Answers GETs by URL fragment (first match), everything else with {}. */
const routes: [string | RegExp, unknown][] = [
  ["/coordinator", { conversation_id: "c0", employee, session_state: "active" }],
  // One thread's full view (the panel replaces the list's item with it).
  [/\/api\/threads\/[^/?]+(\?|$)|\/threads\/\d+(\?|$)/, t12],
  ["/threads", [t12]],
  ["/messages", { items: [], next_cursor: null }],
  ["/questions", []],
  ["/waiting", { questions: [], reviews: [] }],
  ["/deliverables", { items: [], storage_bytes: 0 }],
  ["/schedules", []],
  ["/api/me", { id: "u1", email: "a@b.c", display_name: "liu", role: "admin", active: true, max_nodes: null }],
  ["/api/projects/p1", project],
  ["/api/projects", [project]],
];

async function mountMain(path: string, openNo: number | null) {
  vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
    const url = input instanceof Request ? input.url : String(input);
    const hit = routes.find(([k]) => (typeof k === "string" ? url.includes(k) : k.test(url)));
    return json(hit ? hit[1] : {});
  });
  const blank = { render: () => null };
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: "/projects/:pid", component: blank }, { path: "/projects/:pid/threads/:no", component: blank }, { path: "/:p(.*)*", component: blank }] });
  await router.push(path);
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const w = mount(Main, { props: { openNo }, global: { plugins: [[VueQueryPlugin, { queryClient }], router, ElementPlus] as never[] }, attachTo: document.body });
  for (let i = 0; i < 5; i++) await flushPromises();
  return { w, router };
}
const aside = () => document.querySelector<HTMLElement>("aside[aria-label=讨论串]")!;

beforeEach(() => {
  window.localStorage.clear();
  Object.defineProperty(window, "innerWidth", { configurable: true, value: 1440 });
  // Media queries follow innerWidth (the panel only shows from lg up).
  const query = (q: string) => ({ matches: Number(/min-width:\s*(\d+)px/.exec(q)?.[1] ?? Infinity) <= window.innerWidth, addEventListener() {}, removeEventListener() {} });
  vi.stubGlobal("matchMedia", query);
});
afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  document.body.innerHTML = "";
});

describe("Main thread panel", () => {
  it("keeps one width when a thread opens and closes; no strip at the default", async () => {
    const { w } = await mountMain("/projects/p1", null);
    expect(aside().style.width).toBe(`${PANEL_DEFAULT}px`);
    await w.setProps({ openNo: 12 });
    for (let i = 0; i < 3; i++) await flushPromises();
    expect(aside().style.width).toBe(`${PANEL_DEFAULT}px`);
    expect(w.find("[data-testid=coordinator-peek]").exists()).toBe(false);
    expect(w.find("main [inert]").exists()).toBe(false);
    expect(w.find("main").classes()).not.toContain("overflow-clip");
    await w.setProps({ openNo: null });
    for (let i = 0; i < 3; i++) await flushPromises();
    expect(aside().style.width).toBe(`${PANEL_DEFAULT}px`);
    w.unmount();
  }, 20_000);

  it("never squeezes the chat into a strip on a phone, where the panel is hidden", async () => {
    Object.defineProperty(window, "innerWidth", { configurable: true, value: 400 });
    window.localStorage.setItem(panelKey("u1"), "5000");
    const { w } = await mountMain("/projects/p1", null);
    expect(w.find("[data-testid=coordinator-peek]").exists()).toBe(false);
    expect(w.find("main [inert]").exists()).toBe(false);
    w.unmount();
  });
  it("a panel dragged to the widest leaves an inert strip that goes back to the chat with room for it", async () => {
    window.localStorage.setItem(panelKey("u1"), "5000");
    const { w, router } = await mountMain("/projects/p1/threads/12", 12);
    // jsdom has no layout or ResizeObserver: the board falls back to the window width
    expect(aside().style.width).toBe(`${1440 - COORDINATOR_PEEK}px`);
    const peek = w.get("[data-testid=coordinator-peek]");
    expect(peek.attributes("aria-label")).toBe("回到项目统筹会话");
    expect(w.get("main > div").attributes("inert")).toBeDefined();
    expect(w.find("main").classes()).toContain("overflow-clip");
    await peek.trigger("click");
    await flushPromises();
    expect(router.currentRoute.value.fullPath).toBe("/projects/p1");
    expect(aside().style.width).toBe(`${1440 - COORDINATOR_COMPACT}px`);
    expect(w.find("[data-testid=coordinator-peek]").exists()).toBe(false);
    w.unmount();
  }, 20_000);

  it("moves focus from the coordinator chat to the panel when the strip takes over", async () => {
    const { w } = await mountMain("/projects/p1", null);
    const box = w.get("main textarea").element as HTMLTextAreaElement;
    box.focus();
    expect(document.activeElement).toBe(box);
    // drag the handle all the way left (jsdom has no PointerEvent: mouse events with the pointer names)
    const handle = w.get("[role=separator]").element;
    const pointer = (type: string, clientX = 0) => handle.dispatchEvent(new MouseEvent(type, { clientX, bubbles: true, cancelable: true }));
    pointer("pointerdown", 1000);
    pointer("pointermove", 0);
    pointer("pointerup");
    for (let i = 0; i < 3; i++) await flushPromises();
    expect(w.find("[data-testid=coordinator-peek]").exists()).toBe(true);
    expect(document.activeElement).toBe(aside());
    w.unmount();
  }, 20_000);
});

describe("Main across a hinge", () => {
  const book = [{ x: 0, y: 0, width: 540, height: 720 }, { x: 574, y: 0, width: 540, height: 720 }];
  afterEach(() => {
    Object.assign(window, { viewport: undefined, innerHeight: 768 });
    trackPane(window);
    window.dispatchEvent(new Event("resize"));
  });

  it("1114 wide on two screens: no desktop thread panel or its toggle; an old ?panel=library opens the column's library tab", async () => {
    Object.defineProperty(window, "innerWidth", { configurable: true, value: 1114 });
    Object.assign(window, { innerHeight: 720, viewport: { segments: book } });
    trackPane(window);
    window.dispatchEvent(new Event("resize"));
    const { w, router } = await mountMain("/projects/p1?panel=library", null);
    await flushPromises();
    expect(document.querySelector("aside[aria-label=讨论串]")).toBeNull();
    expect(w.find('[aria-label="显示讨论串"], [aria-label="收起讨论串"]').exists()).toBe(false);
    expect(document.querySelector("[data-library-panel]")).toBeNull();
    expect(router.currentRoute.value.query).toEqual({ sheet: "library" });
    w.unmount();
  });

  it("with the overview in the left segment, 资料库 switches that column to its library tab (?sheet=library)", async () => {
    Object.defineProperty(window, "innerWidth", { configurable: true, value: 1114 });
    Object.assign(window, { innerHeight: 720, viewport: { segments: book } });
    trackPane(window);
    window.dispatchEvent(new Event("resize"));
    const { w, router } = await mountMain("/projects/p1", null);
    const button = w.get('[data-desktop-header] [aria-label="资料库"]');
    await button.trigger("click");
    await flushPromises();
    expect(router.currentRoute.value.query).toEqual({ sheet: "library" });
    expect(w.find("[data-library-panel]").exists()).toBe(false);
    expect(button.attributes("aria-pressed")).toBe("true");
    await button.trigger("click");
    await flushPromises();
    expect(router.currentRoute.value.query).toEqual({ sheet: "threads" });
    w.unmount();
  });

  it("the header's 资料库 follows the column's tab picked by hand, with nothing in the address", async () => {
    Object.defineProperty(window, "innerWidth", { configurable: true, value: 1114 });
    Object.assign(window, { innerHeight: 720, viewport: { segments: book } });
    trackPane(window);
    window.dispatchEvent(new Event("resize"));
    const { w, router } = await mountMain("/projects/p1", null);
    const pick = (t: OverviewTab) => mount(defineComponent({ setup: () => useColumnTab().set(t), render: () => null }), { global: { plugins: [router] } });
    const button = () => w.get('[data-desktop-header] [aria-label="资料库"]');
    pick("library");
    await flushPromises();
    expect(router.currentRoute.value.query).toEqual({});
    expect(button().attributes("aria-pressed")).toBe("true");
    pick("threads");
    await flushPromises();
    expect(button().attributes("aria-pressed")).toBe("false");
    w.unmount();
  });

  it("the desktop keeps the library beside the chat", async () => {
    const { w, router } = await mountMain("/projects/p1", null);
    await w.get('[data-desktop-header] [aria-label="资料库"]').trigger("click");
    for (let i = 0; i < 3; i++) await flushPromises();
    expect(router.currentRoute.value.query).toEqual({ panel: "library" });
    expect(w.find('[aria-label="收起讨论串"], [aria-label="显示讨论串"]').exists()).toBe(true);
    const library = w.get("[data-library-panel]").element as HTMLElement;
    expect(library.classList).not.toContain("fixed");
    expect(library.getAttribute("style")).toBeNull();
    w.unmount();
  });
});

describe("Main on a phone", () => {
  it("the library covers the page from body (not inside [data-main]) and hides while the page is under another", async () => {
    Object.defineProperty(window, "innerWidth", { configurable: true, value: 390 });
    Object.assign(window, { innerHeight: 844 });
    trackPane(window);
    window.dispatchEvent(new Event("resize"));
    const { w } = await mountMain("/projects/p1?panel=library", null);
    const library = document.querySelector<HTMLElement>("[data-library-panel]")!;
    expect(library.parentElement).toBe(document.body);
    expect(library.classList).toContain("fixed");
    await w.setProps({ active: false });
    expect(library.style.display).toBe("none");
    w.unmount();
    Object.assign(window, { innerHeight: 768 });
    trackPane(window);
  });
});
