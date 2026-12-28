// @vitest-environment jsdom
// The main board's thread panel: one width for the list and an open thread; dragged to the
// widest it leaves a clickable strip of the coordinator chat (made inert while squeezed).
import { QueryClient, VueQueryPlugin } from "@tanstack/vue-query";
import { flushPromises, mount } from "@vue/test-utils";
import ElementPlus from "element-plus";
import { createPinia, setActivePinia } from "pinia";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { defineComponent } from "vue";
import { createMemoryHistory, createRouter } from "vue-router";
import { useColumnTab, type OverviewTab } from "@/lib/overviewTab";
import { COORDINATOR_COMPACT, COORDINATOR_PEEK, PANEL_DEFAULT } from "@/lib/panelWidth";
import { trackPane } from "@/lib/layout";
import Main from "@/pages/Main.vue";
import { projectUiKey } from "@/stores/projectUi";
import { question, thread } from "./fixtures";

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
const coordModel = {
  scope: "coordinator",
  employee: "leader",
  runtime: "claude",
  model: "claude-opus-5-6",
  override: "",
  inherited: "claude-opus-5-6",
  session: "",
  live: true,
  members: [],
  agent: { id: "a1", runtime: "claude", model: "claude-opus-5-6" },
  pinned: false,
  effort: "",
  source: "project",
  switch_pending: null,
  choices: [{ id: "a1", runtime: "claude", model: "claude-opus-5-6", enabled: true, ready: true, reason: "" }],
};
const routes: [string | RegExp, unknown][] = [
  ["/coordinator", { conversation_id: "c0", employee, session_state: "active" }],
  ["/conversations/c0/model", coordModel],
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

async function mountMain(path: string, openNo: number | null, overrides: [string | RegExp, unknown][] = []) {
  vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
    const url = input instanceof Request ? input.url : String(input);
    const hit = [...overrides, ...routes].find(([k]) => (typeof k === "string" ? url.includes(k) : k.test(url)));
    return json(await (hit ? hit[1] : {}));
  });
  const blank = { render: () => null };
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: "/projects/:pid", component: blank }, { path: "/projects/:pid/settings", component: blank }, { path: "/projects/:pid/threads/:no", component: blank }, { path: "/:p(.*)*", component: blank }] });
  await router.push(path);
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const w = mount(Main, { props: { openNo }, global: { plugins: [[VueQueryPlugin, { queryClient }], router, ElementPlus] as never[] }, attachTo: document.body });
  for (let i = 0; i < 5; i++) await flushPromises();
  return { w, router };
}
/** What an earlier visit left in storage. */
const remembered = (v: { open?: boolean; view?: string }, user = "u1", pid = "p1") => window.localStorage.setItem(projectUiKey(user, pid), JSON.stringify({ panelOpen: v.open, panelView: v.view }));
const stored = (user = "u1", pid = "p1") => {
  const v = JSON.parse(window.localStorage.getItem(projectUiKey(user, pid)) ?? "null");
  return v && JSON.parse(JSON.stringify({ open: v.panelOpen, view: v.panelView }));
};
const settle = async () => {
  for (let i = 0; i < 4; i++) await flushPromises();
};
const milestones = {
  state: "ready",
  rev: "1",
  items: [{ id: "m1", pos: 1, title: "阶段一", done_when: "", status: "doing", tasks_total: 1, tasks_done: 0, done_at: null, created_at: "", updated_at: "" }],
};
const withMilestones: [string, unknown][] = [["/milestones", milestones]];
const panelTab = () => aside()?.querySelector('[aria-label="任务视图"] [aria-selected=true]')?.textContent?.trim() ?? null;
const aside = () => document.querySelector<HTMLElement>("aside[aria-label=任务]")!;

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
  it("shows the floating milestone capsule while closed, and opens when clicked", async () => {
    remembered({ open: false });
    const { w, router } = await mountMain("/projects/p1", null);
    expect(document.querySelector("aside[aria-label=任务]")).toBeNull();
    const fab = w.get("[data-milestone-fab]");
    expect(fab.text()).toContain("任务 1");
    await fab.trigger("click");
    for (let i = 0; i < 3; i++) await flushPromises();
    expect(router.currentRoute.value.query).toEqual({ panel: "threads" });
    expect(aside().style.width).toBe(`${PANEL_DEFAULT}px`);
    expect(w.find("[data-milestone-fab]").exists()).toBe(false);
    w.unmount();
  });

  it("keeps one width when a thread opens and closes; no strip at the default", async () => {
    const { w } = await mountMain("/projects/p1?panel=threads", null);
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

  it("gathers task waiting cards at the end of coordinator chat, avoids duplicating an open right-panel task, and keeps fab count identical", async () => {
    const q0 = question("q0", { conversation_id: "c0", thread_no: null, text: "统筹的问题" });
    const q12 = question("q12", { conversation_id: "t12", thread_no: 12, text: "任务 12 的提问" });
    const q13 = question("q13", { conversation_id: "t13", thread_no: 13, text: "任务 13 的提问" });
    const t13 = thread(13, { id: "t13", title: "通知渠道" });
    const waitingBody = {
      questions: [q0, q12, q13],
      reviews: [],
      items: [
        { id: "q0", kind: "question", project_id: "p1", project_name: "agent team", thread_no: null, thread_title: "", conversation_id: "c0", question_id: "q0", title: "统筹的问题", detail: "coordinator 提问", asker: "coordinator", url: "/projects/p1?card=q0", at: "2026-12-25T10:03:00Z" },
        { id: "q13", kind: "question", project_id: "p1", project_name: "agent team", thread_no: 13, thread_title: "通知渠道", conversation_id: "t13", question_id: "q13", title: "任务 13 的提问", detail: "lead-1 提问", asker: "lead-1", url: "/projects/p1/threads/13?card=q13", at: "2026-12-25T10:02:00Z" },
        { id: "q12", kind: "question", project_id: "p1", project_name: "agent team", thread_no: 12, thread_title: "员工通信", conversation_id: "t12", question_id: "q12", title: "任务 12 的提问", detail: "lead-1 提问", asker: "lead-1", url: "/projects/p1/threads/12?card=q12", at: "2026-12-25T10:01:00Z" },
      ],
    };
    vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
      const url = input instanceof Request ? input.url : String(input);
      if (url.includes("/waiting")) return json(waitingBody);
      if (url.includes("/conversations/c0/questions")) return json([q0]);
      if (url.includes("/conversations/t12/questions")) return json([q12]);
      if (url.includes("/conversations/t13/questions")) return json([q13]);
      if (url.includes("/projects/p1/threads")) return json([t12, t13]);
      const hit = routes.find(([k]) => (typeof k === "string" ? url.includes(k) : k.test(url)));
      return json(hit ? hit[1] : {});
    });
    const blank = { render: () => null };
    const router = createRouter({ history: createMemoryHistory(), routes: [{ path: "/projects/:pid", component: blank }, { path: "/projects/:pid/threads/:no", component: blank }, { path: "/:p(.*)*", component: blank }] });
    await router.push("/projects/p1");
    const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const w = mount(Main, { props: { openNo: null }, global: { plugins: [[VueQueryPlugin, { queryClient }], router, ElementPlus] as never[] }, attachTo: document.body });
    for (let i = 0; i < 6; i++) await flushPromises();

    // No task open: both #12 and #13 appear at the end of CoordinatorChat, and hand button shows all 3 waiting items.
    expect(w.get("[data-fab-count]").text()).toBe("3");
    expect(w.get("[data-task-cards]").text()).toContain("任务 12 的提问");
    expect(w.get("[data-task-cards]").text()).toContain("任务 13 的提问");

    // Open #12 in the right panel: #12 disappears from CoordinatorChat trailing cards (not duplicated!), while hand button still shows 3!
    await router.push("/projects/p1/threads/12");
    await w.setProps({ openNo: 12 });
    for (let i = 0; i < 6; i++) await flushPromises();
    expect(w.get("[data-fab-count]").text()).toBe("3");
    expect(w.get("[data-task-cards]").text()).not.toContain("任务 12 的提问");
    expect(w.get("[data-task-cards]").text()).toContain("任务 13 的提问");
    w.unmount();
  }, 20_000);

  it("never squeezes the chat into a strip on a phone, where the panel is hidden", async () => {
    Object.defineProperty(window, "innerWidth", { configurable: true, value: 400 });
    window.localStorage.setItem(projectUiKey("u1", "p1"), JSON.stringify({ panelWidth: 5000 }));
    const { w } = await mountMain("/projects/p1", null);
    expect(w.find("[data-testid=coordinator-peek]").exists()).toBe(false);
    expect(w.find("main [inert]").exists()).toBe(false);
    w.unmount();
  });
  it("a panel dragged to the widest leaves an inert strip that goes back to the chat with room for it", async () => {
    window.localStorage.setItem(projectUiKey("u1", "p1"), JSON.stringify({ panelWidth: 5000 }));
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
    expect(JSON.parse(window.localStorage.getItem(projectUiKey("u1", "p1"))!).panelWidth).toBe(1440 - COORDINATOR_COMPACT);
    expect(w.find("[data-testid=coordinator-peek]").exists()).toBe(false);
    w.unmount();
  }, 20_000);

  it("moves focus from the coordinator chat to the panel when the strip takes over", async () => {
    const { w } = await mountMain("/projects/p1?panel=threads", null);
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

describe("Main remembers the task panel", () => {
  const press = async (el: Element | null | undefined) => {
    (el as HTMLElement).click();
    await settle();
  };
  const button = (label: string, root: ParentNode = document) => root.querySelector(`[aria-label="${label}"]`);
  const tab = (label: string) => [...aside().querySelectorAll('[aria-label="任务视图"] [role=tab]')].find((t) => t.textContent?.trim() === label);
  /** Leaves for another page and comes back by the bare address, as 首页 → 统筹 does; `reload` also drops what the page held in memory. */
  async function comeBack(w: { unmount: () => void }, reload = false) {
    w.unmount();
    if (reload) setActivePinia(createPinia());
    return mountMain("/projects/p1", null, withMilestones);
  }

  it("opens on 全部任务 the first time, with or without milestones, and stores nothing by itself", async () => {
    for (const overrides of [[], withMilestones]) {
      const { w, router } = await mountMain("/projects/p1", null, overrides);
      expect(panelTab()).toBe("全部任务");
      expect(router.currentRoute.value.query).toEqual({});
      expect(stored()).toBeNull();
      w.unmount();
    }
  }, 20_000);

  it.each([
    ["the panel's X on the bare address", "/projects/p1", null, () => button("关闭", aside())],
    ["the panel's X on ?panel=", "/projects/p1?panel=threads", null, () => button("关闭", aside())],
    ["收起任务面板 on the bare address", "/projects/p1", null, () => button("收起任务面板")],
    ["收起任务面板 on ?panel=", "/projects/p1?panel=threads", null, () => button("收起任务面板")],
    ["收起任务面板 over an open task", "/projects/p1/threads/12", 12, () => button("收起任务面板")],
    ["an open task's X", "/projects/p1/threads/12", 12, () => button("关闭", aside())],
  ] as const)("stays closed after %s", async (_name, path, no, target) => {
    const first = await mountMain(path, no);
    await press(target());
    await first.w.setProps({ openNo: null }); // ThreadRoute follows the address
    await settle();
    expect(first.router.currentRoute.value.fullPath).toBe("/projects/p1");
    expect(aside()).toBeNull();
    expect(stored().open).toBe(false);
    const { w } = await comeBack(first.w, true);
    expect(aside()).toBeNull();
    w.unmount();
  }, 20_000);

  it("keeps the picked tab, and closing keeps it for the next time the panel opens", async () => {
    const first = await mountMain("/projects/p1", null, withMilestones);
    await press(tab("里程碑"));
    expect(panelTab()).toBe("里程碑");
    const second = await comeBack(first.w, true);
    expect(second.router.currentRoute.value.query).toEqual({});
    expect(panelTab()).toBe("里程碑");
    await press(button("关闭", aside()));
    const third = await comeBack(second.w, true);
    expect(aside()).toBeNull();
    await press(button("显示任务面板"));
    expect(panelTab()).toBe("里程碑");
    expect(stored()).toEqual({ open: true, view: "milestones" });
    third.w.unmount();
  }, 20_000);

  it.each([
    ["里程碑 0/1", withMilestones, "里程碑"],
    ["里程碑等你确认", [["/milestones", { ...milestones, state: "draft" }]] as [string, unknown][], "里程碑"],
    ["任务 1", [], "全部任务"],
  ])("the capsule 「%s」 opens what it names", async (label, overrides, shown) => {
    remembered({ open: false, view: "threads" });
    const { w } = await mountMain("/projects/p1", null, overrides);
    const fab = document.querySelector("[data-milestone-fab]");
    expect(fab?.textContent?.trim()).toBe(label);
    await press(fab);
    expect(panelTab()).toBe(shown);
    expect(stored()).toEqual({ open: true, view: shown === "里程碑" ? "milestones" : "threads" });
    w.unmount();
  }, 20_000);

  it("an address naming a tab wins and is remembered", async () => {
    remembered({ open: false, view: "threads" });
    const first = await mountMain("/projects/p1?panel=milestones", null, withMilestones);
    expect(panelTab()).toBe("里程碑");
    const { w } = await comeBack(first.w, true);
    expect(panelTab()).toBe("里程碑");
    w.unmount();
  }, 20_000);

  it.each([true, false])("the library leaves it as it was (open: %s)", async (open) => {
    remembered({ open, view: "milestones" });
    const { w } = await mountMain("/projects/p1", null, withMilestones);
    await press(button("资料库"));
    expect(document.querySelector("[data-library-panel]")).not.toBeNull();
    expect(aside()).toBeNull();
    await press(button("资料库"));
    expect(document.querySelector("[data-library-panel]")).toBeNull();
    expect(panelTab()).toBe(open ? "里程碑" : null);
    expect(stored()).toEqual({ open, view: "milestones" });
    w.unmount();
  }, 20_000);

  it("an open task shows without reopening the panel for good; 返回 goes to the list", async () => {
    remembered({ open: false, view: "milestones" });
    const { w, router } = await mountMain("/projects/p1/threads/12", 12, withMilestones);
    expect(aside()).not.toBeNull();
    expect(stored().open).toBe(false);
    await press([...aside().querySelectorAll("button, a")].find((b) => /返回/.test(b.getAttribute("aria-label") ?? "")));
    expect(router.currentRoute.value.fullPath).toBe("/projects/p1?panel=milestones");
    w.unmount();
  }, 20_000);

  it("the settings dialog leaves the panel as it is", async () => {
    remembered({ open: true, view: "milestones" });
    const { w } = await mountMain("/projects/p1/settings", null, withMilestones);
    expect(panelTab()).toBe("里程碑");
    expect(stored()).toEqual({ open: true, view: "milestones" });
    w.unmount();
  }, 20_000);

  describe("where the default width would squeeze the chat into the strip", () => {
    const SIDEBAR = 256; // as in the browser: 1024 leaves a 768 board, 1056 one of 800
    const resize = async (width: number) => {
      Object.defineProperty(window, "innerWidth", { configurable: true, value: width });
      window.dispatchEvent(new Event("resize"));
      await settle();
    };
    beforeEach(() => {
      vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockImplementation(() => new DOMRect(0, 0, window.innerWidth - SIDEBAR, 800));
    });

    it("1024: starts closed without recording it, and opens once the window is 1056", async () => {
      await resize(1024);
      const { w } = await mountMain("/projects/p1", null);
      expect(aside()).toBeNull();
      expect(w.find("[data-milestone-fab]").exists()).toBe(true);
      expect(stored()).toBeNull();
      await resize(1056);
      expect(panelTab()).toBe("全部任务");
      expect(w.find("[data-testid=coordinator-peek]").exists()).toBe(false);
      expect(stored()).toBeNull();
      w.unmount();
    }, 20_000);

    it("1056: starts open, beside a usable chat", async () => {
      await resize(1056);
      const { w } = await mountMain("/projects/p1", null);
      expect(panelTab()).toBe("全部任务");
      expect(w.find("[data-testid=coordinator-peek]").exists()).toBe(false);
      w.unmount();
    }, 20_000);

    it.each([[1024, true], [1056, false]])("%i: what the user left it as wins (open: %s)", async (width, open) => {
      remembered({ open });
      await resize(width);
      const { w } = await mountMain("/projects/p1", null);
      expect(aside() !== null).toBe(open);
      w.unmount();
    }, 20_000);
  });

  it("waits for the user before opening, and stores nothing under another name", async () => {
    let signIn = (_: unknown) => {};
    const me = new Promise((resolve) => (signIn = resolve));
    remembered({ open: false });
    const { w } = await mountMain("/projects/p1", null, [["/api/me", me]]);
    expect(aside()).toBeNull();
    signIn({ id: "u2", email: "b@b.c", display_name: "b", role: "user", active: true, max_nodes: null });
    await settle();
    expect(panelTab()).toBe("全部任务");
    expect(stored()).toEqual({ open: false });
    expect(stored("u2")).toBeNull();
    expect(Object.keys(window.localStorage).filter((k) => k.startsWith("at:project-ui:"))).toEqual([projectUiKey("u1", "p1")]);
    w.unmount();
  }, 20_000);

  it("does not open by itself on a phone; a tab picked in the sheet does not touch open", async () => {
    Object.defineProperty(window, "innerWidth", { configurable: true, value: 390 });
    Object.assign(window, { innerHeight: 844 });
    trackPane(window);
    window.dispatchEvent(new Event("resize"));
    remembered({ open: false });
    const { w, router } = await mountMain("/projects/p1", null, withMilestones);
    expect(aside()).toBeNull();
    expect(document.querySelector("[data-overview]")).toBeNull();
    await router.push("/projects/p1?sheet=threads");
    await settle();
    const tabs = [...document.querySelectorAll<HTMLElement>('[data-overview] [aria-label="任务视图"] [role=tab]')];
    expect(tabs.map((t) => t.getAttribute("aria-selected"))).toEqual(["true", "false"]); // 里程碑 first, as before
    await press(tabs[1]);
    expect(tabs[1].getAttribute("aria-selected")).toBe("true");
    expect(stored()).toEqual({ open: false, view: "threads" });
    w.unmount();
    Object.assign(window, { innerHeight: 768 });
    trackPane(window);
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
    expect(document.querySelector("aside[aria-label=任务]")).toBeNull();
    expect(w.find('[aria-label="显示任务面板"], [aria-label="收起任务面板"]').exists()).toBe(false);
    expect(document.querySelector("[data-library-panel]")).toBeNull();
    expect(router.currentRoute.value.query).toEqual({ sheet: "library" });
    w.unmount();
  });

  it("with the overview in the left segment, 资料库 switches that column to its library tab (?sheet=library)", async () => {
    Object.defineProperty(window, "innerWidth", { configurable: true, value: 1114 });
    Object.assign(window, { innerHeight: 720, viewport: { segments: book } });
    trackPane(window);
    window.dispatchEvent(new Event("resize"));
    remembered({ open: true });
    const { w, router } = await mountMain("/projects/p1", null);
    expect(aside()).toBeNull();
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
    expect(w.find('[aria-label="收起任务面板"], [aria-label="显示任务面板"]').exists()).toBe(true);
    const library = w.get("[data-library-panel]").element as HTMLElement;
    expect(library.classList).not.toContain("fixed");
    expect(library.getAttribute("style")).toBeNull();
    w.unmount();
  });
});

describe("Main on a phone", () => {
  it("renders coordinator composer without extra spaces and with the model switcher chip", async () => {
    const { w } = await mountMain("/projects/p1", null);
    const box = w.get("textarea#boss");
    expect(box.attributes("placeholder")).toContain("说需求或问进度，统筹会开任务去做");
    expect(w.get('[data-testid="composer-hint"]').text()).toBe("统筹只分派、不改代码");
    expect(w.get('[data-testid="composer-model"]').text()).toContain("Opus 5.6 · Claude Code");
    w.unmount();
  });

  it("shows the milestone flag + done/total pill inside the top-right overview button on a phone", async () => {
    Object.defineProperty(window, "innerWidth", { configurable: true, value: 390 });
    Object.assign(window, { innerHeight: 844 });
    trackPane(window);
    window.dispatchEvent(new Event("resize"));
    vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
      const url = input instanceof Request ? input.url : String(input);
      if (url.includes("/milestones")) {
        return json({
          state: "ready",
          rev: "1",
          items: [
            { id: "m1", pos: 1, title: "阶段一", done_when: "", status: "done", tasks_total: 2, tasks_done: 2, done_at: null, created_at: "", updated_at: "" },
            { id: "m2", pos: 2, title: "阶段二", done_when: "", status: "doing", tasks_total: 3, tasks_done: 0, done_at: null, created_at: "", updated_at: "" },
            { id: "m3", pos: 3, title: "阶段三", done_when: "", status: "todo", tasks_total: 0, tasks_done: 0, done_at: null, created_at: "", updated_at: "" },
          ],
        });
      }
      if (/\/api\/projects\/p1(\?|$)/.test(url)) return json({ ...project, waiting: 4, milestones: { state: "ready", done: 1, total: 3, current: "阶段二" } });
      const hit = routes.find(([k]) => (typeof k === "string" ? url.includes(k) : k.test(url)));
      return json(hit ? hit[1] : {});
    });
    const blank = { render: () => null };
    const router = createRouter({ history: createMemoryHistory(), routes: [{ path: "/projects/:pid", component: blank }, { path: "/:p(.*)*", component: blank }] });
    await router.push("/projects/p1");
    const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const w = mount(Main, { props: { openNo: null }, global: { plugins: [[VueQueryPlugin, { queryClient }], router, ElementPlus] as never[] }, attachTo: document.body });
    for (let i = 0; i < 6; i++) await flushPromises();
    const btn = w.get("[data-overview-button]");
    expect(btn.text()).toContain("1/3");
    expect(btn.get("[data-waiting-badge]").text()).toBe("4");
    w.unmount();
    Object.assign(window, { innerHeight: 768 });
    trackPane(window);
  });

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
