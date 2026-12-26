// @vitest-environment jsdom
// #81 K4: the phone header is back (#107; ☰ before) · the page's centre · round buttons. On the project chat the centre
// is the project capsule (the 切换项目 sheet) and the right button opens the overview with what waits
// on the user; on a thread the centre is 「项目名 ›」 over the thread capsule (the thread menu) and the
// right button goes back to the list (toList: covered with the history length in
// mobileKeepAlive.test.ts). From md up the headers stay as they were.
import { QueryClient, VueQueryPlugin } from "@tanstack/vue-query";
import { flushPromises, mount } from "@vue/test-utils";
import ElementPlus from "element-plus";
import { afterEach, describe, expect, it, vi } from "vitest";
import { createMemoryHistory, createRouter } from "vue-router";
import { keys } from "@/api/queries";
import type { ProjectView } from "@/api/views";
import DetailHeader from "@/components/app/thread/DetailHeader.vue";
import OverviewButton from "@/components/shell/OverviewButton.vue";
import { waitingCount } from "@/lib/inbox";
import MainHeader from "@/pages/main/MainHeader.vue";
import { question, resizeWindow, thread, waitingItem } from "./fixtures";

const project = { id: "p1", name: "agent team", pinned: false, archived: false, waiting: 3, repos: [], icon: "" } as unknown as ProjectView;
const waiting = {
  questions: [question("q1"), question("q2", { status: "answered" }), question("q3", { audience: "lead" }), question("q4")],
  reviews: [thread(7)],
  items: [waitingItem("q1"), waitingItem("q4"), waitingItem("r7", { kind: "acceptance", thread_no: 7, question_id: null })],
};

function screen(phone: boolean) {
  vi.stubGlobal("matchMedia", (q: string) => ({ matches: q.includes("max-width") ? phone : !phone, addEventListener() {}, removeEventListener() {} }));
  resizeWindow(phone ? 390 : 1440);
}

function mountWith(c: unknown, props: Record<string, unknown>) {
  vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
    const url = input instanceof Request ? input.url : String(input);
    const body = url.includes("/projects/p1/waiting") ? waiting : url.match(/\/api\/projects\/p1$/) ? project : [];
    return new Response(JSON.stringify(body), { status: 200, headers: { "Content-Type": "application/json" } });
  });
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  qc.setQueryData(keys.waiting("p1"), waiting);
  qc.setQueryData(keys.project("p1"), project);
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: "/:p(.*)*", component: { render: () => null } }] });
  return mount(c as never, { props: props as never, global: { plugins: [[VueQueryPlugin, { queryClient: qc }], router, ElementPlus] as never[] } });
}

afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

describe("phone header of the project chat", () => {
  it("opens the project switcher sheet from the capsule and the overview from the right, with a waiting badge", async () => {
    screen(true);
    const w = mountWith(MainHeader, { project, threads: [], panel: "none", place: "sheet" });
    await flushPromises();
    expect(w.find("[data-desktop-header]").exists()).toBe(false);
    const bar = w.get("[data-mobile-topbar]");
    const capsule = bar.get("[data-project-capsule]");
    expect(capsule.text()).toContain("agent team");
    await capsule.trigger("click");
    await flushPromises();
    expect(document.querySelector("[data-project-switch-list]")?.textContent).toContain("agent team 项目首页");
    expect(bar.get("[data-waiting-badge]").text()).toBe("3"); // q1, q4 and the thread to accept
    await bar.get("[data-overview-button]").trigger("click");
    expect(w.emitted("overview")).toHaveLength(1);
  });

  it("renders MilestonePill in OverviewButton when milestones are ready, and shrinks the project capsule before ProjectTabs", async () => {
    screen(true);
    const withMs = { ...project, milestones: { state: "ready", done: 1, total: 3, current: "M2" } } as unknown as ProjectView;
    const wEmpty = mountWith(MainHeader, { project, threads: [], panel: "none", place: "sheet" });
    await flushPromises();
    expect(wEmpty.find("[data-overview-button] [data-pill]").exists()).toBe(false);

    const msList = {
      state: "ready",
      items: [
        { id: "m1", pos: 1, title: "M1", done_when: "", status: "done", tasks_total: 1, tasks_done: 1, done_at: null, created_at: "", updated_at: "" },
        { id: "m2", pos: 2, title: "M2", done_when: "", status: "doing", tasks_total: 1, tasks_done: 0, done_at: null, created_at: "", updated_at: "" },
        { id: "m3", pos: 3, title: "M3", done_when: "", status: "todo", tasks_total: 0, tasks_done: 0, done_at: null, created_at: "", updated_at: "" },
      ],
    };
    vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
      const url = input instanceof Request ? input.url : String(input);
      const body = url.includes("/projects/p1/waiting") ? waiting : url.includes("/projects/p1/milestones") ? msList : url.match(/\/api\/projects\/p1$/) ? withMs : [];
      return new Response(JSON.stringify(body), { status: 200, headers: { "Content-Type": "application/json" } });
    });
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    qc.setQueryData(keys.waiting("p1"), waiting);
    qc.setQueryData(keys.project("p1"), withMs);
    qc.setQueryData(keys.milestones("p1"), msList);
    const router = createRouter({ history: createMemoryHistory(), routes: [{ path: "/:p(.*)*", component: { render: () => null } }] });
    const w = mount(MainHeader, { props: { project: withMs, threads: [], panel: "none", place: "sheet" }, global: { plugins: [[VueQueryPlugin, { queryClient: qc }], router, ElementPlus] as never[] } });
    await flushPromises();

    const pill = w.get("[data-overview-button] [data-pill]");
    expect(pill.text()).toBe("1/3");
    expect(w.get("[data-overview-button]").classes()).toContain("has-[[data-pill]]:!w-auto");
    // Shrink hierarchy: capsule slot (shrink-[999], min-w-10) gives way before ProjectTabs (shrink, min-w-[132px]).
    expect(w.get(".at-cap-slot").classes()).toEqual(expect.arrayContaining(["w-[68px]", "min-w-10", "shrink-[999]"]));
    expect(w.get("[data-project-tabs]").classes()).toEqual(expect.arrayContaining(["min-w-[132px]", "max-w-full", "shrink"]));
  });

  it("keeps the wide header with project switcher, 首页/统筹 tabs, and right-hand buttons", async () => {
    screen(false);
    const w = mountWith(MainHeader, { project, threads: [], panel: "threads", place: "panel" });
    await flushPromises();
    expect(w.find("[data-mobile-topbar]").exists()).toBe(false);
    const header = w.get("[data-desktop-header]");
    // Every labelled control, in order: the project switcher, project tabs, then the header's buttons.
    expect(header.findAll("[aria-label]").map((e) => e.attributes("aria-label"))).toEqual(["切换项目", "项目页面", "资料库", "收起任务面板", "办公室", "更多"]);
    expect(header.get('[aria-label="切换项目"]').text()).toContain("agent team");
    expect(header.find("[data-back-button]").exists()).toBe(false);
    expect(header.find("[data-project-capsule]").exists()).toBe(false);
  });
});

describe("phone header of a thread", () => {
  const t = thread(12, { id: "t12", title: "员工通信", project_id: "p1" });

  it("shows 「项目名 ›」 over the thread capsule (the thread menu) and goes back to the list from the right", async () => {
    screen(true);
    const w = mountWith(DetailHeader, { thread: t });
    await flushPromises();
    const bar = w.get("[data-mobile-topbar]");
    const link = bar.get("[data-project-link]");
    expect(link.attributes("href")).toBe("/projects/p1");
    expect(link.text()).toContain("agent team");
    const capsule = bar.get('button[aria-label="任务 #12 的操作"]');
    expect(capsule.text()).toContain("#12 员工通信");
    expect(bar.find('[aria-label="返回任务列表"]').exists()).toBe(false);
    await bar.get("[data-overview-button]").trigger("click");
    expect(w.emitted("back")).toHaveLength(1);
  });

  it("keeps the wide thread header (‹, capsule, actions)", async () => {
    screen(false);
    const w = mountWith(DetailHeader, { thread: t });
    await flushPromises();
    expect(w.find("[data-mobile-topbar]").exists()).toBe(false);
    // ‹ · the title capsule · outline · the actions capsule (nodes, resolve/archive, ⋯) · ✕, in order.
    expect(w.findAll("[aria-label]").map((e) => e.attributes("aria-label"))).toEqual(["返回任务列表", "进行中", "会话大纲（0 轮）", "节点：还没有分配节点", "标记为已解决", "任务 #12 的操作", "关闭"]);
    expect(w.findAll("[data-capsule]").map((e) => e.attributes("data-capsule"))).toEqual(["title", "actions"]);
    expect(w.get('[data-capsule="title"]').text()).toContain("#12 员工通信");
    expect(w.get('[data-capsule="actions"]').find("[data-node]").exists()).toBe(true);
    expect(w.find("[data-project-link]").exists()).toBe(false);
  });
});

describe("waiting badge", () => {
  it("counts open questions to the user and threads to accept", () => {
    expect(waitingCount(waiting as never)).toBe(3);
    expect(waitingCount(undefined)).toBe(0);
  });
  it("shows no badge when nothing waits", async () => {
    screen(true);
    const w = mountWith(OverviewButton, { pid: "p2" });
    await flushPromises();
    expect(w.find("[data-waiting-badge]").exists()).toBe(false);
  });
});
