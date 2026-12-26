// @vitest-environment jsdom
// The home's task list as a whole (#176): its menu, keys, a milestone picked with its older tasks, batches with 撤销.
import { flushPromises } from "@vue/test-utils";
import { ElMessage } from "element-plus";
import { afterEach, describe, expect, it, vi } from "vitest";
import { h, reactive } from "vue";
import { keys } from "@/api/queries";
import type { Milestone, ThreadView } from "@/api/views";
import MilestoneList from "@/components/app/milestones/MilestoneList.vue";
import { SELECTION_BOTTOM, SELECTION_TOP } from "@/components/app/milestones/milestones";
import { closeTopOverlay } from "@/lib/overlay";
import { LONG_PRESS_MS } from "@/lib/longPress";
import Overview from "@/pages/Overview.vue";
import { home, milestone, milestones, project, resizeWindow, thread } from "./fixtures";
import { mountPage, seedHome, serve, writes } from "./mountPage";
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
  /** What the page gives the list: changing it is the page's data coming in, another project, 编辑. */
  const at = reactive({ pid: "p1", threads: list, editing: false, picking: false });
  const Host = { render: () => h("div", [h("div", { id: SELECTION_TOP }), h(MilestoneList, { ...at, selectable: true, "onUpdate:editing": (on: boolean) => (at.editing = on), "onUpdate:picking": (on: boolean) => (at.picking = on), onOpen: (no: number) => opened.push(no) }), h("input", { id: "box" }), h("div", { id: SELECTION_BOTTOM })]) };
  const page = await mountPage(Host, "/projects/p1/overview", "/projects/:pid/overview", (qc) => {
    for (const pid of ["p1", "p2"]) qc.setQueryData(keys.milestones(pid), { ...milestones(m ? [m] : []), ...counts });
    qc.setQueryData(keys.project("p1"), project("p1"));
    qc.setQueryData(keys.coordinator("p1"), { conversation_id: "c1", employee: null });
  });
  shown = page.w;
  const row = (no: number) => page.w.get(`[data-task-row='${no}']`);
  const picked = () => page.w.findAll("[data-picked]").map((r) => Number(r.attributes("data-task")));
  const bar = () => document.querySelector("[data-selection-bar]")?.textContent?.replace(/\s+/g, " ").trim() ?? "";
  const key = async (target: Element, init: KeyboardEventInit) => (target.dispatchEvent(new KeyboardEvent("keydown", { bubbles: true, cancelable: true, ...init })), await flushPromises());
  return { ...page, at, opened, row, picked, bar, key };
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

/** An answer that comes when `answer` is called. */
function later(body: unknown) {
  let answer = () => {};
  const wait = new Promise<unknown>((resolve) => (answer = () => resolve(body)));
  return { route: () => wait, answer: async () => (answer(), await new Promise((r) => setTimeout(r)), await flushPromises()) };
}
const ofP2 = tasks.map((t) => ({ ...t, id: `p2-${t.no}`, project_id: "p2" }));
const toastAction = (label: string) => [...document.querySelectorAll<HTMLElement>("[data-toast-action]")].filter((b) => b.textContent === label).at(-1);
const chipOf = (w: Awaited<ReturnType<typeof open>>["w"], label: string) => w.findAll("[data-task-filters] button").find((b) => b.text().startsWith(label))!;

describe("what is picked follows what is on screen", () => {
  it("编辑 in the list's place lets go of what is picked, and the keys do nothing there", async () => {
    const calls = serve({});
    const { row, w, at, key } = await open();
    await row(1).trigger("click", { ctrlKey: true });
    expect(at.picking).toBe(true);
    await w.get("[data-milestone-edit]").trigger("click");
    await flushPromises();
    expect(w.find("[data-task-row]").exists()).toBe(false);
    await key(document.body, { key: "e" });
    expect(writes(calls)).toEqual([]);
    expect(at.picking).toBe(false);
    at.editing = false;
    await flushPromises();
    expect(w.findAll("[data-picked]")).toHaveLength(0);
  });

  it("a task that the filter no longer keeps is not acted on", async () => {
    const calls = serve({});
    const { row, w, at, key, bar } = await open([...tasks, thread(4, { milestone_id: "a", status: "running" })]);
    await chipOf(w, "进行中").trigger("click");
    await row(3).trigger("click", { ctrlKey: true });
    await row(4).trigger("click", { ctrlKey: true });
    at.threads = [...tasks, thread(4, { milestone_id: "a", status: "done" })];
    await flushPromises();
    expect(bar()).toContain("已选 1");
    await key(document.body, { key: "e" });
    expect(writes(calls).map((c) => (c.body as { ids: string[] }).ids)).toEqual([["t3"]]);
  });

  it("finished tasks that are folded stay picked", async () => {
    serve({});
    const many = Array.from({ length: 8 }, (_, i) => thread(i + 1, { milestone_id: "a", status: "done" }));
    const { w, bar } = await open(many, { ...a, tasks_total: 8, tasks_done: 8 });
    await w.get("[data-milestone-id=a] [role=checkbox]").trigger("click");
    await flushPromises();
    expect(w.findAll("[data-task-row]")).toHaveLength(5);
    expect(bar()).toContain("已选 8");
  });

  it("the Android back button lets go first", async () => {
    serve({});
    const { row, picked } = await open();
    await row(1).trigger("click", { ctrlKey: true });
    expect(closeTopOverlay()).toBe(true);
    await flushPromises();
    expect(picked()).toEqual([]);
    expect(closeTopOverlay()).toBe(false);
  });
});

describe("another project meanwhile", () => {
  async function archivedThenP2() {
    const answer = { done: [{ id: "t1", no: 1 }], skipped: [{ id: "t3", no: 3, code: "bad_state", reason: "x" }] };
    const calls = serve({ [BATCH]: answer, "POST /api/projects/p2/threads/batch": answer });
    const page = await open();
    await page.row(1).trigger("click", { ctrlKey: true });
    await page.row(3).trigger("click", { ctrlKey: true });
    await page.key(page.row(3).element, { key: "e" });
    await vi.waitFor(() => expect(toastAction("查看")).toBeTruthy());
    Object.assign(page.at, { pid: "p2", threads: ofP2 });
    await flushPromises();
    return { ...page, calls };
  }
  it("撤销 goes to the project the tasks are in", async () => {
    const { calls } = await archivedThenP2();
    toastAction("撤销")!.click();
    await flushPromises();
    expect(writes(calls)[1]).toEqual({ method: "POST", path: "/api/projects/p1/threads/batch", body: { action: "unarchive", ids: ["t1"] } });
  });
  it("查看 picks nothing in the other one", async () => {
    const { picked } = await archivedThenP2();
    toastAction("查看")!.click();
    await flushPromises();
    expect(picked()).toEqual([]);
  });

  it("the later calls of a long batch stay with it too", async () => {
    const many = Array.from({ length: 205 }, (_, i) => thread(i + 1, { milestone_id: "a", status: "done" }));
    const first = later({ done: [], skipped: [] });
    const calls = serve({ [BATCH]: first.route });
    const { w, at } = await open(many, { ...a, tasks_total: 205, tasks_done: 205 });
    await w.get("[data-milestone-id=a] [role=checkbox]").trigger("click");
    await flushPromises();
    document.querySelector<HTMLElement>("[data-act=archive]")!.click();
    await flushPromises();
    Object.assign(at, { pid: "p2", threads: ofP2 });
    await first.answer();
    await vi.waitFor(() => expect(writes(calls)).toHaveLength(2));
    expect(writes(calls)[1].path).toBe("/api/projects/p1/threads/batch");
  });

  const cut = { ...a, tasks_total: 5, tasks_done: 4 };
  const whole = [...tasks, thread(8, { milestone_id: "a", status: "done" }), thread(9, { milestone_id: "a", status: "done" })];
  it("tasks asked for before are not picked in the other project", async () => {
    const list = later(whole);
    serve({ "GET /api/projects/p1/threads": list.route });
    const { w, at, picked } = await open(tasks, cut);
    await w.get("[data-milestone-id=a] [role=checkbox]").trigger("click");
    Object.assign(at, { pid: "p2", threads: ofP2 });
    await list.answer();
    expect(picked()).toEqual([]);
    expect(at.picking).toBe(false);
  });
  it("Esc calls off a pick that is still being fetched", async () => {
    const list = later(whole);
    serve({ "GET /api/projects/p1/threads": list.route });
    const { w, key, picked } = await open(tasks, cut);
    await w.get("[data-milestone-id=a] [role=checkbox]").trigger("click");
    await key(document.body, { key: "Escape" });
    await list.answer();
    expect(picked()).toEqual([]);
  });
  it("归档已完成的 N 个 does not run once the project has changed", async () => {
    const list = later(whole);
    const calls = serve({ "GET /api/projects/p1/threads": list.route });
    const { w, at } = await open(tasks, cut);
    w.findComponent({ name: "MilestoneGroupRow" }).vm.$emit("tidy");
    Object.assign(at, { pid: "p2", threads: ofP2 });
    await list.answer();
    expect(writes(calls)).toEqual([]);
  });

  it("the message box of the next project can be used on a phone", async () => {
    resizeWindow(390);
    const next = { ...home({ project: project("p2"), milestones: milestones([a]), threads: ofP2 }) };
    const p2 = later(next);
    serve({ "GET /api/projects/p2/home": p2.route });
    const page = await mountPage(Overview, "/projects/p1/overview", "/projects/:pid/overview", (qc) => seedHome(qc, home({ milestones: milestones([a]), threads: tasks })));
    shown = page.w;
    const inert = () => page.w.get("[data-overview-composer]").attributes("inert");
    await page.w.get("[data-task='1'] [role=checkbox]").trigger("click");
    await flushPromises();
    expect(inert()).toBe("true");
    await page.router.push("/projects/p2/overview");
    await p2.answer();
    await vi.waitFor(() => expect(page.w.find("[data-overview-composer]").exists()).toBe(true));
    expect(inert()).not.toBe("true");
    resizeWindow(1440);
  });
});

describe("keys and presses", () => {
  it("a key held down solves once, and still moves along the rows", async () => {
    const calls = serve({ [BATCH]: { done: [{ id: "t3", no: 3 }], skipped: [] } });
    const { row, key, at } = await open();
    (row(3).element as HTMLElement).focus();
    const down = { key: "Enter", ctrlKey: true, altKey: true };
    await key(row(3).element, down);
    at.threads = [tasks[0], tasks[1], { ...tasks[2], status: "done", phase: serverPhase("done") }];
    await flushPromises();
    await key(row(3).element, { ...down, repeat: true });
    expect(writes(calls).map((c) => (c.body as { action: string }).action)).toEqual(["complete"]);
    const [first, second] = [...document.querySelectorAll<HTMLElement>("[data-task-row]")];
    first.focus();
    await key(first, { key: "ArrowDown", repeat: true });
    expect(document.activeElement).toBe(second);
  });

  it("while a title is edited, its right click and long press are the text field's", async () => {
    serve({});
    const { w, picked } = await open();
    await w.get("[data-task='3']").trigger("contextmenu", { button: 2 });
    await vi.waitFor(() => expect(document.querySelector(".at-point-menu")).not.toBeNull());
    [...document.querySelectorAll<HTMLElement>(".at-point-menu .el-dropdown-menu__item")].find((e) => e.textContent!.includes("重命名"))!.click();
    await flushPromises();
    const box = w.get("[data-task='3'] input").element;
    const right = new MouseEvent("contextmenu", { bubbles: true, cancelable: true });
    box.dispatchEvent(right);
    expect(right.defaultPrevented).toBe(false);
    box.dispatchEvent(Object.assign(new MouseEvent("pointerdown", { bubbles: true }), { pointerType: "touch", isPrimary: true, pointerId: 1 }));
    await new Promise((r) => setTimeout(r, LONG_PRESS_MS + 50));
    expect(picked()).toEqual([]);
  });

  it("a long press while picking picks (or lets go of) that one", async () => {
    serve({});
    const { row, picked } = await open();
    await row(1).trigger("click", { ctrlKey: true });
    const hold = async (no: number) => {
      row(no).element.dispatchEvent(Object.assign(new MouseEvent("pointerdown", { bubbles: true }), { pointerType: "touch", isPrimary: true, pointerId: 1 }));
      await new Promise((r) => setTimeout(r, LONG_PRESS_MS + 50));
      window.dispatchEvent(new MouseEvent("pointerup"));
      await flushPromises();
    };
    await hold(2);
    expect(picked().sort()).toEqual([1, 2]);
    await hold(1);
    expect(picked()).toEqual([2]);
  });

  it("the focus goes to the next row when the archived one leaves", async () => {
    serve({ [BATCH]: { done: [{ id: "t2", no: 2 }], skipped: [] } });
    const { row, key, at, w } = await open();
    const order = w.findAll("[data-task-row]").map((r) => Number(r.attributes("data-task-row")));
    expect(order).toEqual([3, 2, 1]);
    (row(2).element as HTMLElement).focus();
    await key(row(2).element, { key: "e" });
    at.threads = [tasks[0], tasks[2]];
    await flushPromises();
    expect((document.activeElement as HTMLElement).dataset.taskRow).toBe("1");
  });
});

describe("one after another", () => {
  it("a second task goes on while the first is under way; the same one twice is one call", async () => {
    const calls = serve({});
    const { row, key } = await open();
    await key(row(1).element, { key: "e" });
    await key(row(1).element, { key: "e" });
    await key(row(2).element, { key: "e" });
    expect(writes(calls).map((c) => (c.body as { ids: string[] }).ids)).toEqual([["t1"], ["t2"]]);
  });

  it("归档已完成的 1 个 leaves a parent alone whose subtask waits for acceptance; its own 归档 takes both", async () => {
    const calls = serve({});
    const tree = [thread(1, { milestone_id: "a", status: "done" }), thread(2, { milestone_id: "a", parent_no: 1, status: "review", pr_number: 2, pr_state: "open", phase: serverPhase("manual acceptance") })];
    const { w, row, key } = await open(tree, { ...a, tasks_total: 2, tasks_done: 1 });
    w.findComponent({ name: "MilestoneGroupRow" }).vm.$emit("tidy");
    await vi.waitFor(() => expect(toasts()).toContain("跳过 1 个"));
    expect(writes(calls)).toEqual([]);
    await key(row(1).element, { key: "e" });
    expect(writes(calls)).toHaveLength(1);
  });

  it("a row whose menu was replaced by that of the picked ones is no longer marked", async () => {
    serve({});
    const { row, w } = await open();
    await row(1).trigger("click", { ctrlKey: true });
    await row(2).trigger("click", { ctrlKey: true });
    const marked = () => w.findAll("[data-task]").filter((r) => r.classes("bg-raised/60")).map((r) => r.attributes("data-task"));
    await row(3).trigger("contextmenu", { button: 2 });
    // Element says it is open once its transition has ended, which jsdom never runs.
    w.findAllComponents({ name: "ThreadMenu" }).find((m) => m.props("at"))!.vm.$emit("toggle", true);
    await flushPromises();
    expect(marked()).toEqual(["3"]);
    await row(1).trigger("contextmenu", { button: 2 });
    await vi.waitFor(() => expect(document.querySelector("[data-batch-title]")).not.toBeNull());
    expect(marked()).toEqual([]);
  });
});
