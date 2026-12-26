// Which tasks a batch applies to, which it skips, when it asks first and what it says (#176).
import { describe, expect, it } from "vitest";
import type { ThreadView } from "@/api/views";
import { batchConfirm, batchDone, planBatch, whyNone, type BatchAction } from "@/components/app/threadBatch";
import { thread } from "./fixtures";
import { serverPhase } from "./server/words.mjs";

const review = (no: number, over: Partial<ThreadView> = {}) => thread(no, { status: "review", pr_number: no, pr_state: "open", phase: serverPhase("manual acceptance"), ...over });
const nos = (list: ThreadView[]) => list.map((t) => t.no);
const planOf = (action: BatchAction, picked: ThreadView[], all = picked) => planBatch(action, picked, all);

describe("planBatch", () => {
  const every = [thread(1, { status: "running" }), thread(2, { status: "queued" }), thread(3, { status: "paused" }), thread(4, { status: "waiting" }), review(5), thread(6, { status: "done" }), thread(7, { status: "failed" }), thread(8, { status: "archived" })];

  it.each<[BatchAction, number[], number[], number]>([
    ["complete", [1, 2, 3, 4], [5], 4],
    ["archive", [1, 2, 3, 4, 6, 7], [5], 4],
    ["reopen", [6, 7], [], 0],
    ["unarchive", [8], [], 0],
  ])("%s applies to %j and leaves %j waiting", (action, apply, waiting, unfinished) => {
    const p = planOf(action, every);
    expect([nos(p.apply), nos(p.waiting), p.unfinished]).toEqual([apply, waiting, unfinished]);
  });

  it("skips a PR that is being merged or waits for its checks; one already merged is an ordinary task", () => {
    const checks = review(1, { phase: serverPhase("checks pr") });
    expect(nos(planOf("archive", [checks, review(2, { pr_state: "accepting" }), review(3, { pr_state: "merged" })]).waiting)).toEqual([1, 2]);
  });

  it("archives a single task that waits for acceptance, as its menu offers, but never completes it", () => {
    expect(nos(planOf("archive", [review(5)]).apply)).toEqual([5]);
    expect(nos(planOf("complete", [review(5)]).waiting)).toEqual([5]);
  });

  it("takes subtasks along, counts them as unfinished, and skips a parent whose subtask waits for acceptance", () => {
    const tree = [thread(1, { status: "done" }), thread(2, { status: "running", parent_no: 1 }), thread(3, { status: "done", parent_no: 2 }), thread(4, { status: "done" }), thread(9, { status: "archived", parent_no: 1 })];
    const p = planOf("archive", [tree[0], tree[3]], tree);
    expect([nos(p.apply), nos(p.along), p.unfinished]).toEqual([[1, 4], [2, 3], 1]);
    expect(nos(planOf("archive", [tree[0], tree[1]], tree).along)).toEqual([3]);
    expect(nos(planOf("complete", [tree[0], tree[1]], tree).along)).toEqual([]);
    const held = planOf("archive", [tree[0], tree[3]], [...tree, review(6, { parent_no: 2 })]);
    expect([nos(held.apply), nos(held.waiting)]).toEqual([[4], [1]]);
  });
});

describe("batchConfirm", () => {
  const done = [thread(1, { status: "done" }), thread(2, { status: "failed" })];
  it("finished tasks only: runs at once, unless always asked", () => {
    expect(batchConfirm(planOf("archive", done))).toBeNull();
    expect(batchConfirm(planOf("archive", done), true)).toMatchObject({ title: "归档 2 个任务？", confirmLabel: "归档 2 个" });
    expect(batchConfirm(planOf("archive", []), true)).toBeNull();
  });
  it("unfinished ones: says how many stop, what 撤销 brings back and what is left alone", () => {
    const text = batchConfirm(planOf("archive", [...done, thread(3, { status: "running" }), review(4)]))!.description;
    expect(text).toBe("其中 1 个还没做完，会停掉正在做的工作；撤销后变为已暂停。另有 1 个等你验收，不会动。");
    expect(batchConfirm(planOf("complete", [thread(3, { status: "running" }), thread(5, { status: "paused" })]))!.description).toContain("撤销后会重新打开");
  });
  it("one task alone does not ask, one with subtasks does", () => {
    const one = thread(3, { status: "running" });
    expect(batchConfirm(planOf("archive", [one]))).toBeNull();
    expect(batchConfirm(planOf("archive", [one], [one, thread(4, { status: "running", parent_no: 3 })]))!.description).toContain("会连带归档 1 个子任务");
  });
});

describe("what it says", () => {
  it("one line for the whole batch", () => {
    expect(batchDone("archive", 12, [review(1), review(2)], 0)).toBe("已归档 12 个，跳过 2 个等你验收");
    expect(batchDone("archive", 3, [review(1), review(2, { phase: serverPhase("checks pr") })], 1)).toBe("已归档 3 个，跳过 2 个还有 PR 没合并，1 个没有成功");
  });
  it("why a button is grey", () => {
    expect(whyNone(planOf("complete", [thread(1, { status: "done" })]))).toBe("选中的任务都已经结束");
    expect(whyNone(planOf("archive", [thread(1, { status: "archived" })]))).toBe("选中的任务都已归档");
    expect(whyNone(planOf("archive", [review(1), review(2)]))).toContain("等你验收");
    expect(whyNone(planOf("complete", [review(1), thread(2, { status: "done" })]))).toContain("其余的已经结束");
    expect(whyNone(planOf("archive", [thread(1)]))).toBe("");
  });
});
