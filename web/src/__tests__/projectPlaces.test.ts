// @vitest-environment jsdom
// Switching projects, 首页 ↔ 统筹 and reloading bring a project's pages back as they were left, through the app's own
// router, sidebar and board.
import { onlineManager, QueryClient, VueQueryPlugin } from "@tanstack/vue-query";
import { flushPromises, mount } from "@vue/test-utils";
import ElementPlus from "element-plus";
import { createPinia, setActivePinia } from "pinia";
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import { createMemoryHistory, RouterView } from "vue-router";
import type { ThreadStatus } from "@/api/views";
import { resetRecentMemory } from "@/lib/recentNav";
import { trackPane } from "@/lib/layout";
import { panelKey } from "@/lib/panelWidth";
import { makeRouter } from "@/router";
import { projectUiKey } from "@/stores/projectUi";
import { thread } from "./fixtures";

const now = new Date().toISOString();
const project = (id: string, name: string) => ({
  id, name, kind: "project", description: "", goal: "", context: "", repo: null, repos: [], branch: "main", git_connection_id: null, pinned: false, archived: false, work_mode: "worktree",
  auto_approve: false, merge_policy: "pr", office_layout: "default", waiting: 0, icon: "", coordinator_pick: { agent: "", model: "", effort: "" }, lead_pick: { agent: "", model: "", effort: "" }, auto_resume: false,
  threads_active: 0, created_at: now, updated_at: now,
});
const status = { state: "idle", substate: "", bubble: "", bubble_kind: "", task_id: "", task_kind: "", tier: "", role: "", since: now, seq: 1 };
const employee = { id: "e0", name: "leader", tier: "coordinator", role: "coordinator", title: "项目统筹", runtime: "claude", node: { id: "n1", name: "rc", online: true }, look: null, status };
const stone = (id: string, title: string, st: string) => ({ id, pos: 1, title, done_when: "", status: st, tasks_total: 1, tasks_done: 0, tasks_archived: 0, done_at: null, created_at: "", updated_at: "" });
const milestones = { state: "ready", rev: "1", archived: 0, done: 0, items: [stone("m1", "阶段一", "doing"), stone("m2", "阶段二", "todo")] };
/** The server cannot answer for tasks (503). */
let broken = false;
let tasks: Record<string, ReturnType<typeof thread>[]>;

function answer(url: string): Response {
  const ok = (body: unknown) => new Response(JSON.stringify(body), { status: 200, headers: { "Content-Type": "application/json" } });
  const { pathname } = new URL(url, "http://localhost");
  const [, pid, rest = ""] = /^\/api\/projects\/([^/]+)(?:\/(.*))?$/.exec(pathname) ?? [];
  const tid = /^\/api\/threads\/([^/]+)$/.exec(pathname)?.[1];
  const all = Object.values(tasks).flat();
  const one = (t: unknown) => (t ? ok(t) : new Response(JSON.stringify({ error: { code: "not_found", message: "gone" } }), { status: 404, headers: { "Content-Type": "application/json" } }));
  if (pathname === "/api/me") return ok({ id: "u1", email: "a@b.c", display_name: "liu", role: "admin", active: true, max_nodes: null });
  if (pathname === "/api/projects") return ok([project("p1", "甲"), project("p2", "乙")]);
  if (broken && (tid || rest.startsWith("threads"))) return new Response(JSON.stringify({ error: { code: "unavailable", message: "boom" } }), { status: 503, headers: { "Content-Type": "application/json" } });
  if (tid) return one(all.find((t) => t.id === tid));
  if (rest.startsWith("threads/")) return one(tasks[pid]?.find((t) => `threads/${t.no}` === rest));
  if (rest === "threads") return ok(tasks[pid]);
  if (rest === "milestones") return ok(milestones);
  if (rest === "coordinator") return ok({ conversation_id: `c-${pid}`, employee, session_state: "active" });
  if (rest === "waiting") return ok({ questions: [], reviews: [], items: [] });
  if (rest === "deliverables") return ok({ items: [], storage_bytes: 0 });
  if (rest === "home") return ok({ project: project(pid, pid), waiting: [], milestones, threads: tasks[pid], changes: { items: [], unread: 0 }, findings: [], recent_deliverables: [] });
  if (pid && !rest) return ok(project(pid, pid === "p1" ? "甲" : "乙"));
  if (pathname.endsWith("/messages")) return ok({ items: [], next_cursor: null });
  return ok(pathname.endsWith("s") ? [] : {});
}

const cleanups: (() => void)[] = [];
/** A page load at `path`: a new app that only shares localStorage with the one before. */
async function load(path: string, width = 1440) {
  cleanups.splice(0).forEach((f) => f());
  setActivePinia(createPinia());
  resetRecentMemory();
  Object.defineProperty(window, "innerWidth", { configurable: true, value: width });
  trackPane(window);
  window.dispatchEvent(new Event("resize"));
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const router = makeRouter(queryClient, createMemoryHistory());
  await router.push(path);
  const w = mount(RouterView, { global: { plugins: [[VueQueryPlugin, { queryClient }], router, ElementPlus] as never[] }, attachTo: document.body });
  cleanups.push(() => w.unmount());
  const at = () => router.currentRoute.value.fullPath;
  await settle();
  return { router, at };
}
const settle = async () => {
  for (let i = 0; i < 12; i++) {
    await flushPromises();
    await new Promise((r) => setTimeout(r, 5));
  }
};
const press = async (el: Element | null | undefined) => {
  expect(el).toBeTruthy();
  (el as HTMLElement).click();
  await settle();
};
/** Widens the panel by `dx`. */
async function drag(dx: number) {
  const handle = document.querySelector("[role=separator]")!;
  for (const [type, clientX] of [["pointerdown", 1000], ["pointermove", 1000 - dx], ["pointerup", 1000 - dx]] as const) handle.dispatchEvent(new MouseEvent(type, { clientX, bubbles: true, cancelable: true }));
  await settle();
}
const byText = (selector: string, text: string) => [...document.querySelectorAll<HTMLElement>(selector)].find((e) => e.textContent?.trim() === text);
const sidebar = (name: string) => byText("[data-shell-nav] a span.truncate", name);
const pageTab = (name: string) => byText("[data-project-tabs] [role=tab]", name);
const aside = () => document.querySelector<HTMLElement>("aside[aria-label=任务]");
const panelTab = () => aside()?.querySelector('[aria-label="任务视图"] [aria-selected=true]')?.textContent?.trim() ?? null;
const entry = (pid: string) => JSON.parse(localStorage.getItem(projectUiKey("u1", pid)) ?? "null");
const milestoneOpen = (id: string) => document.querySelector(`[data-milestone-id=${id}] [aria-expanded]`)?.getAttribute("aria-expanded");

// The lazy pages, loaded once: a click then only waits for its data.
beforeAll(() => Promise.all([import("@/pages/ThreadRoute.vue"), import("@/pages/Overview.vue"), import("@/pages/ProjectsIndex.vue"), import("@/components/shell/ProjectShellRoute.vue")]), 60_000);
beforeEach(() => {
  localStorage.clear();
  broken = false;
  tasks = { p1: [thread(12, { id: "t12", project_id: "p1", title: "员工通信" })], p2: [thread(5, { id: "t5", project_id: "p2", title: "部署" })] };
  vi.stubGlobal("matchMedia", (q: string) => {
    const min = Number(/min-width:\s*(\d+)px/.exec(q)?.[1] ?? 0);
    const max = Number(/max-width:\s*(\d+)px/.exec(q)?.[1] ?? Infinity);
    return { matches: /width/.test(q) && window.innerWidth >= min && window.innerWidth <= max, addEventListener() {}, removeEventListener() {} };
  });
  vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => answer(input instanceof Request ? input.url : String(input)));
});
afterEach(() => {
  cleanups.splice(0).forEach((f) => f());
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  document.body.innerHTML = "";
});

describe("coming back to a project", { timeout: 40_000 }, () => {
  it("A → B → A restores the open task, the tab, the milestones and the width; B is its own; a reload too", async () => {
    let app = await load("/projects/p1");
    await press(byText('[aria-label="任务视图"] [role=tab]', "里程碑"));
    await press(document.querySelector("[data-milestone-id=m2] [aria-expanded]"));
    await press(byText("[data-task-filters] button", "进行中 1"));
    await drag(100);
    const width = aside()!.style.width;
    expect(width).toBe("540px");
    await app.router.push("/projects/p1/threads/12/members");
    await settle();

    await press(sidebar("乙"));
    expect(app.at()).toBe("/projects/p2/overview"); // never been there: its home
    await press(pageTab("统筹"));
    expect(app.at()).toBe("/projects/p2");
    expect(panelTab()).toBe("全部任务");
    expect(aside()!.style.width).toBe("440px"); // not A's
    await press(aside()!.querySelector('[aria-label="关闭"]'));
    expect(aside()).toBeNull();

    for (const reloaded of [false, true]) {
      if (reloaded) app = await load("/projects/p2");
      await press(sidebar("甲"));
      expect(app.at()).toBe("/projects/p1/threads/12/members");
      expect(aside()!.textContent).toContain("员工通信");
      expect(aside()!.style.width).toBe(width);
      await press(sidebar("乙"));
      expect(app.at()).toBe("/projects/p2");
      expect(aside()).toBeNull();
    }

    await app.router.push("/projects/p1");
    await settle();
    expect(panelTab()).toBe("里程碑");
    expect(document.querySelector("[data-task-filters] [aria-pressed=true]")?.textContent?.trim()).toBe("进行中 1");
    await press(byText("[data-task-filters] button", "全部 1"));
    expect([milestoneOpen("m1"), milestoneOpen("m2")]).toEqual(["true", "true"]);
  });

  it("opening on 全部任务 leaves the groups folded as they were: 已归档 by default, then as the user folds them", async () => {
    const t = (no: number, status: ThreadStatus) => thread(no, { id: `t${no}`, project_id: "p1", title: `任务${no}`, status });
    tasks.p1 = [t(12, "running"), t(11, "done"), t(10, "archived")];
    const group = (id: string) => aside()!.querySelector(`[data-group=${id}] > button`);
    const folds = () => ["active", "done", "archived"].map((id) => group(id)?.getAttribute("aria-expanded"));
    await load("/projects/p1");
    expect(panelTab()).toBe("全部任务");
    expect(folds()).toEqual(["true", "true", "false"]);
    expect(aside()!.textContent).not.toContain("任务10");

    await press(group("done"));
    await press(group("archived"));
    const changed = ["true", "false", "true"];
    expect(folds()).toEqual(changed);
    await press(pageTab("首页"));
    await press(pageTab("统筹"));
    expect(folds()).toEqual(changed);
    await press(sidebar("乙"));
    await press(sidebar("甲"));
    expect(folds()).toEqual(changed);
    await load("/projects/p1");
    expect(folds()).toEqual(changed);
  });

  it("首页 → 统筹 comes back with the task; the bare chat stays bare", async () => {
    const { router, at } = await load("/projects/p1/threads/12");
    await press(pageTab("首页"));
    expect(at()).toBe("/projects/p1/overview");
    await press(pageTab("统筹"));
    expect(at()).toBe("/projects/p1/threads/12");
    await press(aside()!.querySelector('[aria-label="关闭"]'));
    await press(pageTab("首页"));
    await press(pageTab("统筹"));
    expect(at()).toBe("/projects/p1");
    expect(aside()).toBeNull();
    await router.push("/projects/p1/overview");
    await settle();
    await press(sidebar("乙"));
    await press(sidebar("甲"));
    expect(at()).toBe("/projects/p1/overview");
  });

  it("a remembered task that is gone gives the bare chat; a link naming it still says so", async () => {
    let app = await load("/projects/p1/threads/12");
    await press(sidebar("乙"));
    tasks.p1 = [];
    app = await load("/projects/p2");
    await press(sidebar("甲"));
    expect(app.at()).toBe("/projects/p1");
    expect(document.body.textContent).not.toContain("找不到任务");
    expect(entry("p1").thread).toBeNull();

    app = await load("/projects/p1/threads/12");
    expect(app.at()).toBe("/projects/p1/threads/12");
    expect(aside()!.textContent).toContain("找不到任务 #12");
    expect(entry("p1").thread).toBeNull();
  });

  it.each(["a 503", "offline"])("%s is not a task that is gone: the address and the memory stay", async (why) => {
    await load("/projects/p1/threads/12");
    const app = await load("/projects/p2");
    broken = why === "a 503";
    onlineManager.setOnline(why !== "offline");
    try {
      await press(sidebar("甲"));
      expect(app.at()).toBe("/projects/p1/threads/12");
      expect(entry("p1").thread).toEqual({ no: 12, view: null });
      expect(document.body.textContent).not.toContain("找不到任务");
    } finally {
      onlineManager.setOnline(true);
    }
  });

  it("the width from when all projects shared one leaves the chat usable, and dragging does not change it", async () => {
    localStorage.setItem(panelKey("u1"), "760");
    vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockImplementation(() => new DOMRect(0, 0, window.innerWidth - 256, 800));
    await load("/projects/p1", 1100);
    expect(aside()!.style.width).toBe(`${1100 - 256 - 360}px`);
    expect(document.querySelector("[data-testid=coordinator-peek]")).toBeNull();
    await drag(200); // the user's own choice may squeeze it
    expect(document.querySelector("[data-testid=coordinator-peek]")).not.toBeNull();
    expect(localStorage.getItem(panelKey("u1"))).toBe("760");
  });

  it("a phone comes back to the page, not to the task's own page", async () => {
    await load("/projects/p1/threads/12");
    const { router } = await load("/projects", 390);
    const row = byText("[data-testid=project-row] a, a[data-testid=project-row]", "甲") ?? [...document.querySelectorAll("a")].find((a) => a.getAttribute("href")?.startsWith("/projects/p1"));
    expect(row?.getAttribute("href")).toBe("/projects/p1");
    await router.push("/projects/p1/overview");
    await settle();
    await press(pageTab("统筹"));
    expect(router.currentRoute.value.fullPath).toBe("/projects/p1");
  });
});
