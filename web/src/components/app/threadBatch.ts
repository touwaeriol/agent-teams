// 解决 / 归档 / … of several tasks at once: which of them an action applies to, which it skips and what it says. Nothing is
// asked first: whatever a batch does, 撤销 brings back (删除 and 验收通过 are not batches). The same rules as one task's menu (threadMenu.menuItems) plus two: a task whose PR still waits is never
// part of a batch, and archiving a parent takes its subtasks along. Pure: threadBatch.test.ts.
import { $t } from "@/i18n";
import type { BatchAction, ThreadView } from "@/api/views";
import { ACCEPTANCE_LABEL, awaitsAcceptance, threadPhase } from "@/lib/phase";
import { menuItems } from "./threadMenu";

/** What puts a batch back (重新打开 has no way back: the finished state it left is gone). */
export const INVERSE: Partial<Record<BatchAction, BatchAction>> = { complete: "reopen", archive: "unarchive", unarchive: "archive", pin: "unpin", unpin: "pin" };

const ENDED: readonly string[] = ["done", "failed", "archived"];
export const isUnfinished = (t: Pick<ThreadView, "status">): boolean => !ENDED.includes(t.status);
/** Its PR waits for the user, for checks or for the merge: the server refuses 解决, and 归档 would leave the PR behind. */
export const prWaits = (t: Pick<ThreadView, "status" | "pr_state">): boolean =>
  t.pr_state === "accepting" || (t.status === "review" && t.pr_state !== "merged" && t.pr_state !== "closed");

/** The subtasks (and theirs) that archiving the task takes along. */
export function takenAlong(t: ThreadView, all: readonly ThreadView[]): ThreadView[] {
  const subs = all.filter((x) => x.parent_no === t.no && x.status !== "archived");
  return subs.flatMap((s) => [s, ...takenAlong(s, all)]);
}

export interface BatchPlan {
  action: BatchAction;
  /** How many tasks were picked. */
  picked: number;
  apply: ThreadView[];
  /** Left alone because a PR (its own or a subtask's) still waits. */
  waiting: ThreadView[];
  /** Subtasks archived along without having been picked. */
  along: ThreadView[];
}

const STOPS: readonly BatchAction[] = ["complete", "archive"];

/** `all`: every task known, to find the subtasks of the picked ones. */
export function planBatch(action: BatchAction, picked: readonly ThreadView[], all: readonly ThreadView[] = picked): BatchPlan {
  const alongOf = (t: ThreadView) => (action === "archive" ? takenAlong(t, all) : []);
  // One task on its own does what its menu offers: 归档 is there for a task that waits for acceptance.
  const alone = picked.length === 1 && action === "archive";
  const held = (t: ThreadView) => STOPS.includes(action) && !alone && t.status !== "archived" && [t, ...alongOf(t)].some(prWaits);
  const waiting = picked.filter(held);
  const apply = picked.filter((t) => !waiting.includes(t) && menuItems(t)[action]);
  const chosen = new Set(apply.map((t) => t.no));
  const along = [...new Map(apply.flatMap(alongOf).map((t) => [t.no, t])).values()].filter((t) => !chosen.has(t.no));
  return { action, picked: picked.length, apply, waiting, along };
}

const DONE: Record<BatchAction, (n: number) => string> = {
  complete: (n) => $t("已解决 {n} 个", { n }),
  archive: (n) => $t("已归档 {n} 个", { n }),
  unarchive: (n) => $t("已取消归档 {n} 个", { n }),
  reopen: (n) => $t("已重新打开 {n} 个", { n }),
  pin: (n) => $t("已置顶 {n} 个", { n }),
  unpin: (n) => $t("已取消置顶 {n} 个", { n }),
};

/** 等你验收, or (one of them only waits for its checks) the wider reason. */
export const waitingWhy = (waiting: readonly ThreadView[]): string => (waiting.every((t) => awaitsAcceptance(t)) ? ACCEPTANCE_LABEL : $t("还有 PR 没合并"));

const join = (...parts: string[]) => parts.filter(Boolean).join($t("，"));
const refusedText = (n: number) => (n ? $t("{n} 个没有成功", { n }) : "");

/** Shown as 已完成 between a session's turns: not ended, but nothing of it was stopped. */
export const atRest = (t: ThreadView): boolean => isUnfinished(t) && threadPhase(t).group === "done";

/** The tasks among these numbers that had not ended before the plan ran: 撤销 does not start them again. */
export function stoppedOf({ action, apply, along }: BatchPlan, nos: ReadonlySet<number>): ThreadView[] {
  return STOPS.includes(action) ? [...apply, ...along].filter((t) => nos.has(t.no) && isUnfinished(t)) : [];
}

function stoppedText(action: BatchAction, done: number, stopped: number): string {
  if (!stopped) return "";
  if (action === "complete") return $t("没做完的工作已停下");
  return stopped < done ? $t("其中 {n} 个没做完，已停下", { n: stopped }) : $t("都没做完，已停下");
}

/** The one line after a batch: what was done, whose work that stopped, then what was skipped (`refused`: by the server). */
export function batchDone(plan: Pick<BatchPlan, "action" | "waiting">, done: number, stopped: number, refused: number): string {
  const { action, waiting } = plan;
  const skipped = waiting.length ? $t("跳过 {n} 个{why}", { n: waiting.length, why: waitingWhy(waiting) }) : "";
  return join(done ? DONE[action](done) : "", stoppedText(action, done, stopped), skipped, refusedText(refused)) || $t("任务已经是这个状态，没有改动");
}

/** The line after 撤销 of `action`. Stopped work does not go on by itself: archived tasks come back paused, solved ones open again. */
export function batchUndone(action: BatchAction, back: number, stopped: readonly ThreadView[], refused: number): string {
  const changed = action === "archive" ? stopped.filter((t) => t.status !== "paused").length : stopped.length;
  const now = !changed ? "" : action === "archive" ? $t("{n} 个变为已暂停", { n: changed }) : $t("{n} 个已重新打开", { n: changed });
  return join(back ? $t("已撤销") : "", now, refusedText(refused)) || $t("任务已经是这个状态，没有改动");
}

/** Why an action applies to none of the picked tasks (the greyed button's tooltip); "" when it applies to some. */
export function whyNone(plan: BatchPlan): string {
  if (plan.apply.length) return "";
  if (plan.waiting.length === plan.picked) return $t("选中的任务{why}，请先处理", { why: waitingWhy(plan.waiting) });
  if (plan.waiting.length) return $t("选中的任务有的{why}，其余的已经结束", { why: waitingWhy(plan.waiting) });
  return plan.action === "archive" ? $t("选中的任务都已归档") : $t("选中的任务都已经结束");
}
