// @vitest-environment jsdom
// The home's task list as a whole (#176): its menu, keys, a milestone picked with its older tasks, batches with 撤销.
import { flushPromises } from "@vue/test-utils";
import { ElMessage } from "element-plus";
import { afterEach, describe, expect, it, vi } from "vitest";
import { h } from "vue";
import { keys } from "@/api/queries";
import type { Milestone, ThreadView } from "@/api/views";
import MilestoneList from "@/components/app/milestones/MilestoneList.vue";
import { SELECTION_BOTTOM, SELECTION_TOP } from "@/components/app/milestones/milestones";
import { milestone, milestones, project, thread } from "./fixtures";
import { mountPage, serve, writes } from "./mountPage";
import { serverPhase } from "./server/words.mjs";

/** Unmounted after each test: a list left behind would still hear the keys. */
let shown: { unmount: () => void } | null = null;
afterEach(() => {
  shown?.unmount();
  ElMessage.closeAll();
  shown = null;
  vi.restoreAllMocks();
  document.body.innerHTML = "";
});

const a: Milestone = { ...milestone("a", { title: "能记账", status: "doing", tasks_total: 3 }) };
const tasks = [thread(1, { milestone_id: "a", status: "done" }), thread(2, { milestone_id: "a", status: "done" }), thread(3, { milestone_id: "a", status: "running" })];
const toasts = () => document.body.textContent ?? "";
const BATCH = "POST /api/projects/p1/threads/batch";

async function open(list: ThreadView[] = tasks, m: Milestone | null = a, counts: { done?: number; archived?: number } = {}) {
  const opened: number[] = [];
  const Host = { render: () => h("div", [h("div", { id: SELECTION_TOP }), h(MilestoneList, { pid: "p1", threads: list, selectable: true, onOpen: (no: number) => opened.push(no) }), h("input", { id: "box" }), h("div", { id: SELECTION_BOTTOM })]) };
  const page = await mountPage(Host, "/projects/p1/overview", "/projects/:pid/overview", (qc) => {
    qc.setQueryData(keys.milestones("p1"), { ...milestones(m ? [m] : []), ...counts });
    qc.setQueryData(keys.project("p1"), project("p1"));
    qc.setQueryData(keys.coordinator("p1"), { conversation_id: "c1", employee: null });
  });
  shown = page.w;
  const row = (no: number) => page.w.get(`[data-task-row='${no}']`);
  const picked = () => page.w.findAll("[data-picked]").map((r) => Number(r.attributes("data-task")));
  const bar = () => document.querySelector("[data-selection-bar]")?.textContent?.replace(/\s+/g, " ").trim() ?? "";
  const key = async (target: Element, init: KeyboardEventInit) => (target.dispatchEvent(new KeyboardEvent("keydown", { bubbles: true, cancelable: true, ...init })), await flushPromises());
  return { ...page, opened, row, picked, bar, key };
}

describe("picking", () => {
  it("Ctrl and Shift + click pick, a plain click still opens, Esc lets go", async () => {
    serve({});
    const { row, picked, bar, opened, key } = await open();
    await row(3).trigger("click", { ctrlKey: true });
    await row(1).trigger("click", { shiftKey: true });
    expect(picked()).toHaveLength(3);
    expect(bar()).toContain("已选 3");
    expect(bar()).toContain("解决 1");
    expect(bar()).toContain("归档 3");
    await row(2).trigger("click");
    expect(opened).toEqual([2]);
    await key(document.body, { key: "Escape" });
    expect(picked()).toEqual([]);
  });

  it("a milestone's checkbox asks for the tasks the home left out before picking them all", async () => {
    const old = thread(9, { milestone_id: "a", status: "done" });
    serve({ "GET /api/projects/p1/threads": [...tasks, old, thread(8, { milestone_id: "a", status: "archived" })] });
    const { w, picked } = await open(tasks, { ...a, tasks_total: 5, tasks_archived: 1 });
    await w.get("[data-milestone-id=a] [role=checkbox]").trigger("click");
    await vi.waitFor(() => expect(picked().sort()).toEqual([1, 2, 3, 9]));
    expect(w.get("[data-milestone-id=a] [role=checkbox]").attributes("aria-checked")).toBe("true");
  });
});

describe("finished tasks the page left out", () => {
  const listed = [thread(3, { status: "running" }), ...Array.from({ length: 20 }, (_, i) => thread(50 - i, { status: "done" }))];
  const everything = [...listed, ...Array.from({ length: 10 }, (_, i) => thread(20 - i, { status: "done" })), thread(1, { status: "archived" })];
  const chip = (w: Awaited<ReturnType<typeof open>>["w"], label: string) => w.findAll("[data-task-filters] button").find((b) => b.text().startsWith(label))!;
  const rows = (w: Awaited<ReturnType<typeof open>>["w"]) => w.findAll("[data-task-row]").length;

  it("without milestones: the numbers are the server's, five show, all of them come when asked for", async () => {
    const calls = serve({ "GET /api/projects/p1/threads": everything });
    const { w } = await open(listed, null, { done: 30, archived: 1 });
    expect(chip(w, "全部").text()).toBe("全部 31");
    expect(chip(w, "已完成").text()).toBe("已完成 30");
    expect(rows(w)).toBe(6);
    expect(w.get("[data-done-fold]").text()).toBe("还有 25 个已完成");
    expect(calls.some((c) => c.path.startsWith("/api/projects/p1/threads"))).toBe(false);
    await chip(w, "已完成").trigger("click");
    await vi.waitFor(() => expect(rows(w)).toBe(30));
  });

  it("the tasks of no milestone are fetched and picked whole as well", async () => {
    serve({ "GET /api/projects/p1/threads": everything });
    const { w, picked, bar } = await open(listed, a, { done: 32, archived: 1 });
    // Milestone a has three unlisted finished ones of its own on this server.
    expect(w.get("[data-milestone-id=none]").text()).toContain("30 个任务");
    await w.get("[data-milestone-id=none] [role=checkbox]").trigger("click");
    await vi.waitFor(() => expect(bar()).toContain("已选 31"));
    expect(picked().length).toBeGreaterThan(0);
  });

  it("an older server's list counts what the page has", async () => {
    serve({});
    const { w } = await open(listed, null);
    expect(chip(w, "已完成").text()).toBe("已完成 20");
    expect(w.get("[data-done-fold]").text()).toBe("还有 15 个已完成");
  });
});

describe("running", () => {
  it("archives finished tasks at once in one call; 撤销 brings back everything the server changed", async () => {
    const calls = serve({ [BATCH]: { done: [{ id: "t1", no: 1 }, { id: "t2", no: 2 }, { id: "t7", no: 7 }], skipped: [] } });
    const { row, key, picked } = await open();
    await row(1).trigger("click", { ctrlKey: true });
    await row(2).trigger("click", { ctrlKey: true });
    await key(row(2).element, { key: "e" });
    expect(writes(calls)).toEqual([{ method: "POST", path: "/api/projects/p1/threads/batch", body: { action: "archive", ids: [tasks[0].id, tasks[1].id] } }]);
    expect(picked()).toEqual([]);
    await vi.waitFor(() => expect(document.querySelector("[data-toast-action]")).not.toBeNull());
    document.querySelector<HTMLElement>("[data-toast-action]")!.click();
    await flushPromises();
    expect(writes(calls)[1].body).toEqual({ action: "unarchive", ids: ["t1", "t2", "t7"] });
  });

  it("stops unfinished work without asking, and says so; 撤销 says what is paused now", async () => {
    const calls = serve({ [BATCH]: { done: [{ id: tasks[0].id, no: 1 }, { id: tasks[2].id, no: 3 }], skipped: [] } });
    const { row, key } = await open();
    await row(1).trigger("click", { ctrlKey: true });
    await row(3).trigger("click", { ctrlKey: true });
    await key(row(3).element, { key: "e" });
    expect(writes(calls)).toHaveLength(1);
    await vi.waitFor(() => expect(toasts()).toContain("已归档 2 个，其中 1 个没做完，已停下"));
    [...document.querySelectorAll<HTMLElement>("[data-toast-action]")].at(-1)!.click();
    await vi.waitFor(() => expect(toasts()).toContain("已撤销，1 个变为已暂停"));
  });

  it("a session's task that shows 已完成 between its turns is not said to be unfinished; 撤销 says it is paused", async () => {
    serve({ [BATCH]: { done: [{ id: "t4", no: 4 }], skipped: [] } });
    const { row, key } = await open([thread(4, { milestone_id: "a", solo: true, phase: serverPhase("session replied") })]);
    await key(row(4).element, { key: "e" });
    await vi.waitFor(() => expect(toasts()).toContain("#4 已归档"));
    document.querySelector<HTMLElement>("[data-toast-action]")!.click();
    await vi.waitFor(() => expect(toasts()).toContain("已撤销，1 个变为已暂停"));
  });

  it("a task that was so already is no failure, neither among others nor alone", async () => {
    const was = (no: number) => ({ id: `t${no}`, no, code: "unchanged", reason: "任务已经是这个状态，没有改动" });
    serve({ [BATCH]: () => ({ done: [{ id: "t1", no: 1 }], skipped: [was(2)] }) });
    const { row, key } = await open();
    await row(1).trigger("click", { ctrlKey: true });
    await row(2).trigger("click", { ctrlKey: true });
    await key(row(2).element, { key: "e" });
    await vi.waitFor(() => expect(toasts()).toContain("#1 已归档"));
    expect(toasts()).not.toContain("没有成功");
    serve({ [BATCH]: { done: [], skipped: [was(2)] } });
    await key(row(2).element, { key: "e" });
    await vi.waitFor(() => expect(toasts()).toContain("任务已经是这个状态，没有改动"));
    expect(toasts()).not.toContain("没有成功");
    expect(document.querySelector(".el-message--error")).toBeNull();
  });

  it("sends at most 200 in a call, and keeps what was done when a later one fails", async () => {
    const many = Array.from({ length: 205 }, (_, i) => thread(i + 1, { milestone_id: "a", status: "done" }));
    let sent = 0;
    const calls = serve({ [BATCH]: () => (sent++ ? new Error("服务忙") : { done: many.slice(0, 200).map(({ id, no }) => ({ id, no })), skipped: [] }) });
    const { w } = await open(many, { ...a, tasks_total: 205, tasks_done: 205 });
    await w.get("[data-milestone-id=a] [role=checkbox]").trigger("click");
    await flushPromises();
    document.querySelector<HTMLElement>("[data-act=archive]")!.click();
    await vi.waitFor(() => expect(toasts()).toContain("已归档 200 个，5 个没有成功"));
    expect(writes(calls).map((c) => (c.body as { ids: string[] }).ids.length)).toEqual([200, 5]);
  });

  it.each([404, 405])("says the server is too old when it answers %i", async (status) => {
    serve({});
    const { row, key } = await open();
    vi.mocked(globalThis.fetch).mockImplementation(async () => new Response(JSON.stringify({ detail: "Not Found", code: "not_found" }), { status, headers: { "Content-Type": "application/json" } }));
    await key(row(1).element, { key: "e" });
    await vi.waitFor(() => expect(toasts()).toContain("服务端版本过旧"));
  });

  it("keys stay out of text fields", async () => {
    const calls = serve({});
    const { row, key, picked } = await open();
    await row(1).trigger("click", { ctrlKey: true });
    for (const k of ["e", "x", "Escape"]) await key(document.querySelector("#box")!, { key: k });
    expect(picked()).toEqual([1]);
    expect(writes(calls)).toEqual([]);
  });
});

describe("the menu at the pointer", () => {
  const items = () => [...document.querySelectorAll(".at-point-menu .el-dropdown-menu__item")].map((e) => e.textContent!.trim());
  it("is one task's on a row that is not picked, everything picked's on one that is", async () => {
    serve({});
    const { row, picked } = await open();
    await row(1).trigger("click", { ctrlKey: true });
    await row(2).trigger("click", { ctrlKey: true });
    await row(3).trigger("contextmenu", { button: 2 });
    await vi.waitFor(() => expect(items().some((t) => t.includes("删除"))).toBe(true));
    expect(picked().sort()).toEqual([1, 2]);
    await row(1).trigger("contextmenu", { button: 2 });
    await vi.waitFor(() => expect(document.querySelector("[data-batch-title]")?.textContent).toBe("2 个任务"));
    expect(items().some((t) => t.includes("删除"))).toBe(false);
  });
});
