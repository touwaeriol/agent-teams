// Milestones on screen: the project home and the coordinator's panel (MilestoneList), the projects' progress line.
// Pure: milestones.test.ts.
import { $t } from "@/i18n";
import type { Milestone, MilestoneInput, MilestoneList, MilestonesBrief, ThreadView, WaitingItem } from "@/api/views";
import { isUnfinished } from "@/components/app/threadBatch";
import { markdownText } from "@/lib/markdown";
import { ACCEPTANCE_LABEL, threadPhase, type ListGroupId } from "@/lib/phase";
import { threadKind, type ThreadKind } from "@/lib/present";
import { stepAt } from "@/lib/threadList";

export type MilestoneStatus = Milestone["status"];

const ENDED: readonly ThreadKind[] = ["done", "finished", "resolved"];
export const isDone = (t: ThreadView): boolean => ENDED.includes(threadKind(t));
export const liveThreads = (threads: ThreadView[]): ThreadView[] => threads.filter((t) => t.status !== "archived");

export type TaskFilter = "all" | "doing" | "wait" | "review" | "done" | "archived";

/** Where the page has room for TaskSelectionBar while tasks are picked (ids of empty elements). */
export const SELECTION_TOP = "task-selection-top";
export const SELECTION_BOTTOM = "task-selection-bottom";
/** What each filter keeps, by the group the lists show a task in (what waits is split: a decision or the acceptance). */
export const TASK_FILTERS: readonly { id: TaskFilter; label: string; keeps: (group: ListGroupId, kind: ThreadKind) => boolean }[] = [
  { id: "all", label: $t("全部"), keeps: () => true },
  { id: "doing", label: $t("进行中"), keeps: (group) => group === "active" || group === "idle" },
  { id: "wait", label: $t("等你决定"), keeps: (group, kind) => group === "waiting" && kind !== "review" },
  { id: "review", label: ACCEPTANCE_LABEL, keeps: (group, kind) => group === "waiting" && kind === "review" },
  { id: "done", label: $t("已完成"), keeps: (group) => group === "done" },
  { id: "archived", label: $t("已归档"), keeps: (group) => group === "archived" },
];

export function filterTasks(threads: ThreadView[], filter: TaskFilter): ThreadView[] {
  const keeps = TASK_FILTERS.find((f) => f.id === filter)?.keeps;
  return keeps ? threads.filter((t) => keeps(threadPhase(t).group, threadKind(t))) : threads;
}

/** Text and bar colours of a thread's state; states not named are quiet. */
const TONES: Partial<Record<ThreadKind, { text: string; bar: string }>> = {
  wait: { text: "text-warn", bar: "bg-warn" },
  review: { text: "text-review", bar: "bg-review" },
  doing: { text: "text-info", bar: "bg-info" },
  done: { text: "text-ok", bar: "bg-ok" },
  finished: { text: "text-ok", bar: "bg-ok" },
  resolved: { text: "text-ok", bar: "bg-ok" },
  failed: { text: "text-bad", bar: "bg-bad" },
};
export const taskTone = (t: ThreadView) => TONES[threadKind(t)] ?? { text: "text-muted-foreground", bar: "bg-border" };

export const MILESTONE_BAR: Record<MilestoneStatus, string> = { done: "bg-ok", doing: "bg-info", todo: "bg-border" };
export const MILESTONE_LABEL: Record<MilestoneStatus, string> = { done: $t("已完成"), doing: $t("进行中"), todo: $t("未开始") };

export interface TaskLine {
  text: string;
  tone: "normal" | "warn" | "bad";
}

const WAITING_FOR: Partial<Record<WaitingItem["kind"], (title: string) => string>> = {
  question: (title) => $t("等你回答：{title}", { title }),
  approval: (title) => $t("等你批准：{title}", { title }),
};

function resultLine(t: ThreadView): string {
  const pr = t.pr_number ? (t.pr_state === "open" ? $t("已提交 PR #{n}", { n: t.pr_number }) : $t("已合并 PR #{n}", { n: t.pr_number })) : "";
  return [pr, markdownText(t.summary)].filter(Boolean).join(" · ") || $t("已完成");
}

function acceptanceLine(t: ThreadView): string {
  if (!t.pr_number) return t.merge_error ? $t("合并失败，等你处理") : ACCEPTANCE_LABEL;
  return t.merge_error ? $t("PR #{pr_number} 合并失败，等你处理", { pr_number: t.pr_number }) : `PR #${t.pr_number} ${ACCEPTANCE_LABEL}`;
}

/** The line under a task: what it waits on, the step it is at or its result; never what its lead said in chat. */
export function taskLine(t: ThreadView, waiting?: WaitingItem): TaskLine {
  const kind = threadKind(t);
  const { note, label } = threadPhase(t);
  if (ENDED.includes(kind)) return { text: resultLine(t), tone: "normal" };
  if (kind === "failed") return { text: markdownText(t.summary) || $t("执行失败"), tone: "bad" };
  if (kind === "review") return { text: acceptanceLine(t), tone: "warn" };
  const at = stepAt(t);
  const step = at ? $t("第 {n}/{total} 步", { n: at.n, total: at.total }) : "";
  if (kind === "wait") return { text: [step, (waiting && WAITING_FOR[waiting.kind]?.(waiting.title)) || note].filter(Boolean).join(" · "), tone: "warn" };
  return { text: at?.title ? $t("{step}：{title}", { step, title: at.title }) : note || label, tone: "normal" };
}

export interface MilestoneGroup {
  /** null: the tasks that belong to none. */
  milestone: Milestone | null;
  threads: ThreadView[];
  /** How many it has that are not archived: more than `threads` when the page left older ones out. */
  total: number;
}

const inDoneGroup = (t: ThreadView) => threadPhase(t).group === "done";

/**
 * How many tasks are finished, and how many there are, archived ones left out. The page has only the latest ended ones, so
 * the server's count of those is used (an older server gives none: then what the page has). It leaves out a session's task
 * that is done between its turns but has not ended; the page has all of these.
 */
export function taskTotals(list: Partial<Pick<MilestoneList, "done">> | undefined, threads: ThreadView[]): { all: number; done: number } {
  const listed = threads.filter(inDoneGroup);
  const ended = listed.filter((t) => !isUnfinished(t)).length;
  const done = listed.length - ended + Math.max(list?.done ?? 0, ended);
  return { all: threads.length - listed.length + done, done };
}

/** The milestones in order with their threads, then the threads without one (left out when there are none). `all`: how many the project has; not given, `threads` are all of them. */
export function groupByMilestone(items: Milestone[], threads: ThreadView[], all?: number): MilestoneGroup[] {
  const known = new Set(items.map((m) => m.id));
  const groups: MilestoneGroup[] = items.map((milestone) => {
    const mine = threads.filter((t) => t.milestone_id === milestone.id);
    return { milestone, threads: mine, total: all === undefined ? mine.length : Math.max(mine.length, milestone.tasks_total - (milestone.tasks_archived ?? 0)) };
  });
  const loose = threads.filter((t) => !t.milestone_id || !known.has(t.milestone_id));
  const total = Math.max(loose.length, (all ?? 0) - groups.reduce((n, g) => n + g.total, 0));
  return total ? [...groups, { milestone: null, threads: loose, total }] : groups;
}

/** Finished tasks that are still in the list: what 归档已完成的 N 个 archives (null: some are not loaded, their number is not known). */
export function doneToArchive({ milestone, threads, total }: MilestoneGroup): number | null {
  if (milestone) return milestone.tasks_done - (milestone.tasks_archived ?? 0);
  return total > threads.length ? null : threads.filter((t) => t.status === "done").length;
}

/** A group's tasks: the server's count for a milestone, the listed ones for the others (`done` null: some are not loaded, it is not known). */
function tally({ milestone, threads, total }: MilestoneGroup): { done: number | null; total: number } {
  if (milestone) return { done: milestone.tasks_done, total: milestone.tasks_total };
  return total > threads.length ? { done: null, total } : { done: threads.filter(isDone).length, total: threads.length };
}

/** Done / total tasks of a group, their number alone while it is not known how many are done. */
export function groupCount(group: MilestoneGroup): string {
  const { done, total } = tally(group);
  if (done === null) return $t("{n} 个任务", { n: total });
  return total ? $t("{done}/{total} 个任务", { done, total }) : $t("还没拆任务");
}

/** The same where there is little room: the numbers alone. */
export function shortGroupCount(group: MilestoneGroup): string {
  const { done, total } = tally(group);
  if (done === null) return String(total);
  return total ? `${done}/${total}` : $t("还没拆任务");
}

/** Where a narrow list puts a group: under way, to do, done but with open tasks, and last the tasks of no milestone. */
const NARROW_ORDER: Record<MilestoneStatus, number> = { doing: 0, todo: 1, done: 2 };
const narrowRank = (g: MilestoneGroup) => (g.milestone ? NARROW_ORDER[g.milestone.status] : 3);
const isCompleted = (g: MilestoneGroup) => g.milestone?.status === "done" && g.threads.every(isDone);

/** What a list shows, and the completed milestones a narrow one folds into one row (never one that still has open tasks). A wide or filtered list stays as it is. */
export function partitionMilestoneGroups(groups: readonly MilestoneGroup[], narrow: boolean, filter: TaskFilter): { primary: MilestoneGroup[]; completed: MilestoneGroup[] } {
  if (!narrow || filter !== "all") return { primary: [...groups], completed: [] };
  const primary = groups.filter((g) => !isCompleted(g)).sort((a, b) => narrowRank(a) - narrowRank(b));
  return { primary, completed: groups.filter(isCompleted) };
}

/** A milestone's tasks as one bar: how many there are of each colour, archived ones as finished. */
export function barSegments(threads: ThreadView[], archived = 0): { bar: string; n: number }[] {
  const counts = new Map<string, number>(archived ? [[MILESTONE_BAR.done, archived]] : []);
  for (const t of threads) counts.set(taskTone(t).bar, (counts.get(taskTone(t).bar) ?? 0) + 1);
  return [...counts].map(([bar, n]) => ({ bar, n }));
}

export interface ProjectProgress {
  line: string;
  segments: MilestoneStatus[];
}

/** A project's milestones on its card or row (older servers send none). */
export function projectProgress(b: MilestonesBrief | undefined): ProjectProgress {
  if (!b || b.state === "none") return { line: $t("还没有里程碑"), segments: [] };
  if (b.state === "draft") return { line: $t("里程碑草稿（{total} 个）· 等你确认", { total: b.total }), segments: [] };
  const segments = Array.from({ length: b.total }, (_, i): MilestoneStatus => (i < b.done ? "done" : i === b.done && b.current ? "doing" : "todo"));
  return { line: $t("里程碑 {done}/{total} · {current}", { done: b.done, total: b.total, current: b.current || $t("全部完成") }), segments };
}

/** One row of the editor; `key` stays with it while it moves (a new row has no id yet). */
export interface MilestoneRow {
  key: string;
  id?: string;
  title: string;
  doneWhen: string;
}

let added = 0;
export const newRow = (): MilestoneRow => ({ key: `new-${++added}`, title: "", doneWhen: "" });
export const rowsOf = (items: Milestone[]): MilestoneRow[] => (items.length ? items.map((m) => ({ key: m.id, id: m.id, title: m.title, doneWhen: m.done_when })) : [newRow()]);

export function moveRow(rows: MilestoneRow[], from: number, by: number): MilestoneRow[] {
  const to = from + by;
  if (to < 0 || to >= rows.length) return rows;
  const next = [...rows];
  next.splice(to, 0, ...next.splice(from, 1));
  return next;
}

/** What is saved: rows left completely empty are dropped. */
export const rowsToItems = (rows: MilestoneRow[]): MilestoneInput[] =>
  rows.filter((r) => r.title.trim() || r.doneWhen.trim()).map((r) => ({ ...(r.id ? { id: r.id } : {}), title: r.title.trim(), done_when: r.doneWhen.trim() }));

/** Why the list cannot be saved ("" when it can); the server refuses the same. */
export function itemsProblem(items: MilestoneInput[]): string {
  if (!items.length) return $t("至少保留一个里程碑");
  if (items.some((m) => !m.title)) return $t("每个里程碑都要有名称");
  return new Set(items.map((m) => m.title)).size < items.length ? $t("里程碑不能重名") : "";
}
