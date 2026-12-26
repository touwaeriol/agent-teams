// @vitest-environment jsdom
// The home's task list as a whole (#176): its menu, keys, a milestone picked with its older tasks, batches with 撤销.
import { flushPromises } from "@vue/test-utils";
import { afterEach, describe, expect, it, vi } from "vitest";
import { h } from "vue";
import { keys } from "@/api/queries";
import type { Milestone, ThreadView } from "@/api/views";
import MilestoneList from "@/components/app/milestones/MilestoneList.vue";
import { SELECTION_BOTTOM, SELECTION_TOP } from "@/components/app/milestones/milestones";
import { milestone, milestones, project, thread } from "./fixtures";
import { mountPage, serve, writes } from "./mountPage";

/** Unmounted after each test: a list left behind would still hear the keys. */
let shown: { unmount: () => void } | null = null;
afterEach(() => {
  shown?.unmount();
  shown = null;
  vi.restoreAllMocks();
  document.body.innerHTML = "";
});

const a: Milestone = { ...milestone("a", { title: "能记账", status: "doing", tasks_total: 3 }) };
const tasks = [thread(1, { milestone_id: "a", status: "done" }), thread(2, { milestone_id: "a", status: "done" }), thread(3, { milestone_id: "a", status: "running" })];
const BATCH = "POST /api/projects/p1/threads/batch";

async function open(list: ThreadView[] = tasks, m: Milestone = a) {
  const opened: number[] = [];
  const Host = { render: () => h("div", [h("div", { id: SELECTION_TOP }), h(MilestoneList, { pid: "p1", threads: list, selectable: true, onOpen: (no: number) => opened.push(no) }), h("input", { id: "box" }), h("div", { id: SELECTION_BOTTOM })]) };
  const page = await mountPage(Host, "/projects/p1/overview", "/projects/:pid/overview", (qc) => {
    qc.setQueryData(keys.milestones("p1"), milestones([m]));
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

  it("asks before stopping unfinished work", async () => {
    const calls = serve({ [BATCH]: { done: [], skipped: [] } });
    const { row, key } = await open();
    await row(1).trigger("click", { ctrlKey: true });
    await row(3).trigger("click", { ctrlKey: true });
    await key(row(3).element, { key: "e" });
    expect(writes(calls)).toEqual([]);
    expect(document.body.textContent).toContain("其中 1 个还没做完");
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
