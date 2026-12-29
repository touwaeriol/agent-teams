import { describe, expect, it } from "vitest";
import { barSegments, filterTasks, doneToArchive, groupByMilestone, groupCount, partitionMilestoneGroups, shortGroupCount, taskTotals, itemsProblem, moveRow, projectProgress, rowsOf, rowsToItems, taskLine, type MilestoneRow, type TaskFilter } from "@/components/app/milestones/milestones";
import { groupThreads } from "@/lib/threadList";
import { milestone, thread, waitingItem } from "./fixtures";
import { serverPhase } from "./server/words.mjs";

const step = (id: string, status: "todo" | "doing" | "done") => ({ id, title: `步骤 ${id}`, status, pos: 0, auto_done: false, tasks_total: 0, tasks_done: 0 });
const counts = (main_total: number, main_done: number) => ({ ...thread(1).counts, main_total, main_done });

describe("taskLine: what a task waits on, does or gave", () => {
  it("names the question it waits on, after the step it is at", () => {
    const t = thread(12, { status: "waiting", main_tasks: [step("a", "done"), step("b", "doing")], counts: counts(2, 1) });
    expect(taskLine(t, waitingItem("q1", { title: "用哪种登录？" }))).toEqual({ text: "第 2/2 步 · 等你回答：用哪种登录？", tone: "warn" });
  });
  it("names the step under way", () => {
    const t = thread(1, { main_tasks: [step("a", "done"), step("b", "doing"), step("c", "todo")], counts: counts(3, 1) });
    expect(taskLine(t)).toEqual({ text: "第 2/3 步：步骤 b", tone: "normal" });
  });
  it("says what to accept, and that merging failed", () => {
    expect(taskLine(thread(1, { status: "review", pr_number: 4 }))).toEqual({ text: "PR #4 等你验收", tone: "warn" });
    expect(taskLine(thread(1, { status: "review", pr_number: 4, merge_error: "冲突" })).text).toBe("PR #4 合并失败，等你处理");
    expect(taskLine(thread(1, { status: "review" })).text).toBe("等你验收");
  });
  it("gives the result of a finished task", () => {
    expect(taskLine(thread(1, { status: "done", pr_number: 4, pr_state: "merged", summary: "能记账了" })).text).toBe("已合并 PR #4 · 能记账了");
    expect(taskLine(thread(1, { status: "done" })).text).toBe("已完成");
    expect(taskLine(thread(1, { status: "failed", summary: "" }))).toEqual({ text: "执行失败", tone: "bad" });
  });
});

describe("groups and filters", () => {
  const list = [thread(1, { milestone_id: "a" }), thread(2, { milestone_id: "gone" }), thread(3, { milestone_id: "a", status: "done" }), thread(4, { status: "review" })];
  it("keeps the milestones' order and puts the tasks of none last", () => {
    const groups = groupByMilestone([milestone("b"), milestone("a")], list);
    expect(groups.map((g) => [g.milestone?.id ?? null, g.threads.map((t) => t.no)])).toEqual([["b", []], ["a", [1, 3]], [null, [2, 4]]]);
    expect(groupByMilestone([milestone("a")], [list[0]])).toHaveLength(1);
  });
  it("counts with the server's numbers, which know the tasks not listed", () => {
    expect(groupCount({ milestone: milestone("a", { tasks_total: 30, tasks_done: 28 }), threads: [list[0]], total: 30 })).toBe("28/30 个任务");
    expect(groupCount({ milestone: null, threads: [list[0], list[2]], total: 2 })).toBe("1/2 个任务");
    expect(groupCount({ milestone: milestone("b"), threads: [], total: 0 })).toBe("还没拆任务");
  });

  it("counts with the server's numbers when the page left older finished tasks out, and with its own on an older server", () => {
    const listed = [thread(1), thread(2, { status: "done" }), thread(3, { status: "failed", milestone_id: "a" })];
    expect(taskTotals({ done: 40 }, listed)).toEqual({ all: 41, done: 40 });
    expect(taskTotals({}, listed)).toEqual({ all: 3, done: 2 });
    const a = milestone("a", { tasks_total: 12, tasks_done: 11, tasks_archived: 3 });
    const [first, loose] = groupByMilestone([a], listed, 41);
    expect([first.total, loose.total, loose.threads.length]).toEqual([9, 32, 2]);
    expect(groupCount(loose)).toBe("32 个任务");
    expect([doneToArchive(first), doneToArchive(loose), doneToArchive({ ...loose, total: 2 })]).toEqual([8, null, 1]);
    expect(groupByMilestone([a], [], 15).map((g) => g.total)).toEqual([9, 6]);
  });
  it("counts a session's task that is done between its turns, which the server's number leaves out, once and among the finished", () => {
    const between = [thread(90, { solo: true, phase: serverPhase("session replied") }), thread(91, { solo: true, milestone_id: "a", phase: serverPhase("session replied") })];
    const ended = Array.from({ length: 30 }, (_, i) => thread(i + 1, { solo: true, status: "done" }));
    const all = [thread(99), ...between, ...ended];
    // The page has the latest 20 ended ones, the server counts 30.
    for (const listed of [all.slice(0, 23), all]) {
      const totals = taskTotals({ done: ended.length }, listed);
      expect(totals).toEqual({ all: filterTasks(all, "all").length, done: filterTasks(all, "done").length });
      expect(totals).toEqual({ all: 33, done: 32 });
    }
    expect(taskTotals({}, all)).toEqual({ all: 33, done: 32 });
    const groups = groupByMilestone([milestone("a", { tasks_total: 1 })], all.slice(0, 23), 33);
    expect(groups.map((g) => g.total)).toEqual([1, 32]);
  });
  it("keeps the tasks of no milestone last, however old or new they are", () => {
    const at = (no: number, day: string, milestone_id?: string) => thread(no, { milestone_id, created_at: `2026-11-${day}T10:00:00Z`, updated_at: `2026-11-${day}T10:00:00Z` });
    for (const [loose, own] of [["01", "20"], ["20", "01"]]) {
      const threads = [at(1, loose), at(2, own, "a"), at(3, loose), at(4, own, "b")];
      expect(groupByMilestone([milestone("a"), milestone("b")], threads).map((g) => g.milestone?.id ?? null)).toEqual(["a", "b", null]);
    }
  });
  it("filters by state", () => {
    expect(filterTasks(list, "all")).toHaveLength(4);
    expect(filterTasks(list, "review").map((t) => t.no)).toEqual([4]);
    expect(filterTasks(list, "done").map((t) => t.no)).toEqual([3]);
  });
  it("keeps a task in the group the lists show it in", () => {
    const tasks = Object.entries({ "failed past the grace": "waiting", failed: "done", "paused by the user": "idle", "lead working": "active", "manual acceptance": "waiting" }).map(([name, group], i) => {
      const t = thread(i + 1, { status: name.startsWith("failed") ? "failed" : "running", phase: serverPhase(name) });
      expect(groupThreads([t]).map((g) => g.id), name).toEqual([group]);
      return t;
    });
    const nos = (f: TaskFilter) => filterTasks(tasks, f).map((t) => t.no);
    expect({ doing: nos("doing"), wait: nos("wait"), review: nos("review"), done: nos("done") }).toEqual({ doing: [3, 4], wait: [1], review: [5], done: [2] });
  });
});

describe("a narrow list", () => {
  it("counts in numbers alone", () => {
    expect(shortGroupCount({ milestone: milestone("a", { tasks_total: 39, tasks_done: 38 }), threads: [], total: 0 })).toBe("38/39");
    expect(shortGroupCount({ milestone: null, threads: [thread(1), thread(2, { status: "done" })], total: 2 })).toBe("1/2");
    expect(shortGroupCount({ milestone: null, threads: [thread(1)], total: 32 })).toBe("32");
    expect(shortGroupCount({ milestone: milestone("b"), threads: [], total: 0 })).toBe("还没拆任务");
  });

  const items = [
    milestone("done1", { status: "done" }),
    milestone("todo1"),
    milestone("reopened", { status: "done" }),
    milestone("doing1", { status: "doing" }),
    milestone("done2", { status: "done" }),
    milestone("doing2", { status: "doing" }),
    milestone("todo2"),
  ];
  const groups = groupByMilestone(items, [thread(1, { milestone_id: "done1", status: "done" }), thread(2, { milestone_id: "reopened" }), thread(3)]);
  const parts = (narrow: boolean, filter: TaskFilter) => {
    const { primary, completed } = partitionMilestoneGroups(groups, narrow, filter);
    return { primary: primary.map((g) => g.milestone?.id ?? null), completed: completed.map((g) => g.milestone?.id) };
  };
  it("starts with what is under way and folds the completed ones, not one with an open task; the tasks of none stay last", () => {
    expect(parts(true, "all")).toEqual({ primary: ["doing1", "doing2", "todo1", "todo2", "reopened", null], completed: ["done1", "done2"] });
  });
  it("a wide or filtered list keeps its order and folds nothing", () => {
    const asIs = { primary: [...items.map((m) => m.id), null], completed: [] };
    expect(parts(false, "all")).toEqual(asIs);
    expect(parts(true, "doing")).toEqual(asIs);
    expect(parts(true, "done")).toEqual(asIs);
  });

  it("draws the progress as one segment per colour, archived tasks among the finished", () => {
    expect(barSegments([thread(1, { status: "done" }), thread(2), thread(3), thread(4, { status: "done" })], 3)).toEqual([{ bar: "bg-ok", n: 5 }, { bar: "bg-info", n: 2 }]);
    expect(barSegments([])).toEqual([]);
  });
});

describe("projectProgress on a card", () => {
  it("reads as none, a draft, under way and done", () => {
    expect(projectProgress(undefined)).toEqual({ line: "还没有里程碑", segments: [] });
    expect(projectProgress({ state: "draft", total: 3, done: 0, current: "" })).toEqual({ line: "里程碑草稿（3 个）· 等你确认", segments: [] });
    expect(projectProgress({ state: "ready", total: 3, done: 1, current: "能记账" })).toEqual({ line: "里程碑 1/3 · 能记账", segments: ["done", "doing", "todo"] });
    expect(projectProgress({ state: "ready", total: 2, done: 2, current: "" })).toEqual({ line: "里程碑 2/2 · 全部完成", segments: ["done", "done"] });
  });
});

describe("the editor's rows", () => {
  const row = (key: string, patch: Partial<MilestoneRow> = {}): MilestoneRow => ({ key, id: key, title: key, doneWhen: "", ...patch });
  it("starts from the list, or from one empty row", () => {
    expect(rowsOf([milestone("a", { title: "甲", done_when: "能用" })])).toEqual([{ key: "a", id: "a", title: "甲", doneWhen: "能用" }]);
    expect(rowsOf([])).toEqual([expect.objectContaining({ title: "", doneWhen: "" })]);
  });
  it("moves a row, never past the ends", () => {
    const rows = [row("a"), row("b"), row("c")];
    expect(moveRow(rows, 2, -1).map((r) => r.key)).toEqual(["a", "c", "b"]);
    expect(moveRow(rows, 0, -1)).toBe(rows);
    expect(moveRow(rows, 2, 1)).toBe(rows);
  });
  it("saves trimmed rows with their ids, without the empty ones", () => {
    expect(rowsToItems([row("a", { title: " 甲 " }), { key: "new-1", title: "乙", doneWhen: " 好 " }, { key: "new-2", title: " ", doneWhen: "" }])).toEqual([
      { id: "a", title: "甲", done_when: "" },
      { title: "乙", done_when: "好" },
    ]);
  });
  it("says why a list cannot be saved", () => {
    const m = (title: string) => ({ title, done_when: "x" });
    expect(itemsProblem([])).toBe("至少保留一个里程碑");
    expect(itemsProblem([m("")])).toBe("每个里程碑都要有名称");
    expect(itemsProblem([m("甲"), m("甲")])).toBe("里程碑不能重名");
    expect(itemsProblem([m("甲"), m("乙")])).toBe("");
  });
});
