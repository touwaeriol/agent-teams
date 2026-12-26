// Which tasks a batch applies to, which it skips and what it says (#176).
import { describe, expect, it } from "vitest";
import type { BatchAction, ThreadView } from "@/api/views";
import { batchDone, batchUndone, planBatch, stoppedOf, whyNone } from "@/components/app/threadBatch";
import { thread } from "./fixtures";
import { serverPhase } from "./server/words.mjs";

const review = (no: number, over: Partial<ThreadView> = {}) => thread(no, { status: "review", pr_number: no, pr_state: "open", phase: serverPhase("manual acceptance"), ...over });
const nos = (list: ThreadView[]) => list.map((t) => t.no);
const planOf = (action: BatchAction, picked: ThreadView[], all = picked, alone = picked.length === 1) => planBatch(action, picked, all, alone);

describe("planBatch", () => {
  const every = [thread(1, { status: "running" }), thread(2, { status: "queued" }), thread(3, { status: "paused" }), thread(4, { status: "waiting" }), review(5), thread(6, { status: "done" }), thread(7, { status: "failed" }), thread(8, { status: "archived" })];

  it.each<[BatchAction, number[], number[], number[]]>([
    ["complete", [1, 2, 3, 4], [5], [1, 2, 3, 4]],
    ["archive", [1, 2, 3, 4, 6, 7], [5], [1, 2, 3, 4]],
    ["reopen", [6, 7], [], []],
    ["unarchive", [8], [], []],
  ])("%s applies to %j, leaves %j waiting and stops %j", (action, apply, waiting, stopped) => {
    const p = planOf(action, every);
    expect([nos(p.apply), nos(p.waiting), nos(stoppedOf(p, new Set(apply)))]).toEqual([apply, waiting, stopped]);
  });

  it("skips a PR that is being merged or waits for its checks; one already merged is an ordinary task", () => {
    const checks = review(1, { phase: serverPhase("checks pr") });
    expect(nos(planOf("archive", [checks, review(2, { pr_state: "accepting" }), review(3, { pr_state: "merged" })]).waiting)).toEqual([1, 2]);
  });

  it("archives a single task that waits for acceptance, as its menu offers, but never completes it", () => {
    expect(nos(planOf("archive", [review(5)]).apply)).toEqual([5]);
    expect(nos(planOf("complete", [review(5)]).waiting)).toEqual([5]);
  });

  it("a rule that finds a single task is not the user choosing it", () => {
    const tree = [thread(1, { status: "done" }), review(2, { parent_no: 1 })];
    expect(nos(planOf("archive", [tree[0]], tree, false).waiting)).toEqual([1]);
    expect(nos(planOf("archive", [tree[0]], tree, true).apply)).toEqual([1]);
  });

  it("takes subtasks along, whose work stops too, and skips a parent whose subtask waits for acceptance", () => {
    const tree = [thread(1, { status: "done" }), thread(2, { status: "running", parent_no: 1 }), thread(3, { status: "done", parent_no: 2 }), thread(4, { status: "done" }), thread(9, { status: "archived", parent_no: 1 })];
    const p = planOf("archive", [tree[0], tree[3]], tree);
    expect([nos(p.apply), nos(p.along), nos(stoppedOf(p, new Set([1, 2, 3, 4])))]).toEqual([[1, 4], [2, 3], [2]]);
    expect(nos(planOf("archive", [tree[0], tree[1]], tree).along)).toEqual([3]);
    expect(nos(planOf("complete", [tree[0], tree[1]], tree).along)).toEqual([]);
    const held = planOf("archive", [tree[0], tree[3]], [...tree, review(6, { parent_no: 2 })]);
    expect([nos(held.apply), nos(held.waiting)]).toEqual([[4], [1]]);
  });
});

describe("what it says", () => {
  const plan = (action: BatchAction, waiting: ThreadView[] = []) => ({ action, waiting });
  it("one line for the whole batch, with what stopped, what was skipped and what failed", () => {
    expect(batchDone(plan("archive", [review(1), review(2)]), 12, 0, 0)).toBe("已归档 12 个，跳过 2 个等你验收");
    expect(batchDone(plan("archive"), 6, 5, 0)).toBe("已归档 6 个，其中 5 个没做完，已停下");
    expect(batchDone(plan("archive"), 2, 2, 0)).toBe("已归档 2 个，都没做完，已停下");
    expect(batchDone(plan("complete"), 3, 3, 0)).toBe("已解决 3 个，没做完的工作已停下");
    expect(batchDone(plan("archive", [review(1), review(2, { phase: serverPhase("checks pr") })]), 3, 0, 1)).toBe("已归档 3 个，跳过 2 个还有 PR 没合并，1 个没有成功");
    expect(batchDone(plan("archive"), 0, 0, 0)).toBe("任务已经是这个状态，没有改动");
  });
  it("after 撤销, what did not come back as it was", () => {
    const stopped = [thread(1, { status: "running" }), thread(2, { status: "waiting" }), thread(3, { status: "paused" })];
    expect(batchUndone("archive", 6, stopped, 0)).toBe("已撤销，2 个变为已暂停");
    expect(batchUndone("archive", 6, [], 0)).toBe("已撤销");
    expect(batchUndone("complete", 3, stopped, 1)).toBe("已撤销，3 个已重新打开，1 个没有成功");
  });
  it("why a button is grey", () => {
    expect(whyNone(planOf("complete", [thread(1, { status: "done" })]))).toBe("选中的任务都已经结束");
    expect(whyNone(planOf("archive", [thread(1, { status: "archived" })]))).toBe("选中的任务都已归档");
    expect(whyNone(planOf("archive", [review(1), review(2)]))).toContain("等你验收");
    expect(whyNone(planOf("complete", [review(1), thread(2, { status: "done" })]))).toContain("其余的已经结束");
    expect(whyNone(planOf("archive", [thread(1)]))).toBe("");
  });
});
