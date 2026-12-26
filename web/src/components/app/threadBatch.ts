// 解决 / 归档 / … of several tasks at once: which of them an action applies to, which it skips, whether it asks first and
// what it says. The same rules as one task's menu (threadMenu.menuItems) plus two: a task whose PR still waits is never
// part of a batch, and archiving a parent takes its subtasks along. Pure: threadBatch.test.ts.
import { $t } from "@/i18n";
import type { ThreadView } from "@/api/views";
import { ACCEPTANCE_LABEL, awaitsAcceptance } from "@/lib/phase";
import { menuItems } from "./threadMenu";

/** The actions of POST /api/projects/{pid}/threads/batch; each is also a key of menuItems. */
export type BatchAction = "complete" | "archive" | "unarchive" | "reopen" | "pin" | "unpin";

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
  /** How many of apply and along are still going: their work stops. */
  unfinished: number;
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
  return { action, picked: picked.length, apply, waiting, along, unfinished: STOPS.includes(action) ? [...apply, ...along].filter(isUnfinished).length : 0 };
}

export interface BatchConfirm {
  title: string;
  description: string;
  confirmLabel: string;
}

const alongText = (n: number) => (n ? $t("会连带归档 {n} 个子任务。", { n }) : "");
const heldText = (plan: BatchPlan) => (plan.waiting.length ? $t("另有 {n} 个{why}，不会动。", { n: plan.waiting.length, why: waitingWhy(plan.waiting) }) : "");

function stopText({ action, apply, along, unfinished }: BatchPlan): string {
  if (!unfinished) return "";
  const back = action === "archive" ? $t("撤销后变为已暂停") : $t("撤销后会重新打开");
  const all = unfinished === apply.length + along.length;
  return all ? $t("都还没做完，会停掉正在做的工作；{back}。", { back }) : $t("其中 {n} 个还没做完，会停掉正在做的工作；{back}。", { n: unfinished, back });
}

/**
 * What to ask before running the plan; null = run it at once (the toast's 撤销 is enough). Asked when it stops the work
 * of a task that is not finished, except for a single task without subtasks (as its menu always did); `always` asks
 * anyway (归档已完成的 N 个, one click for many tasks).
 */
export function batchConfirm(plan: BatchPlan, always = false): BatchConfirm | null {
  const n = plan.apply.length;
  const touched = n + plan.along.length;
  if (!n || (!always && (!plan.unfinished || touched === 1))) return null;
  const archive = plan.action === "archive";
  const kept = archive && !plan.unfinished ? $t("归档后不再显示在列表里，里程碑进度不变；筛选「已归档」可以找回。") : "";
  return {
    title: archive ? $t("归档 {n} 个任务？", { n }) : $t("把 {n} 个任务标记为已解决？", { n }),
    description: [alongText(plan.along.length), stopText(plan), kept, heldText(plan)].filter(Boolean).join(""),
    confirmLabel: archive ? $t("归档 {n} 个", { n }) : $t("解决 {n} 个", { n }),
  };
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

/** The one line after a batch: what was done, then what was skipped (`failed`: refused or failed on the server). */
export function batchDone(action: BatchAction, done: number, waiting: readonly ThreadView[], failed: number): string {
  const skipped = waiting.length ? $t("跳过 {n} 个{why}", { n: waiting.length, why: waitingWhy(waiting) }) : "";
  const refused = failed ? $t("{n} 个没有成功", { n: failed }) : "";
  return [done ? DONE[action](done) : "", skipped, refused].filter(Boolean).join($t("，"));
}

/** Why an action applies to none of the picked tasks (the greyed button's tooltip); "" when it applies to some. */
export function whyNone(plan: BatchPlan): string {
  if (plan.apply.length) return "";
  if (plan.waiting.length === plan.picked) return $t("选中的任务{why}，请先处理", { why: waitingWhy(plan.waiting) });
  if (plan.waiting.length) return $t("选中的任务有的{why}，其余的已经结束", { why: waitingWhy(plan.waiting) });
  return plan.action === "archive" ? $t("选中的任务都已归档") : $t("选中的任务都已经结束");
}
