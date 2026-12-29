// The right panel's thread list before a thread is opened: status groups, the row's mark and
// line, search and filters, relative times, and which groups the viewer folded (per user,
// in localStorage). Pure and unit-tested.
import { $t } from "@/i18n";
import type { QuestionView, ThreadView } from "@/api/views";
import { liveLine } from "./live";
import { readLocal, writeLocal } from "./persist";
import { LIST_GROUPS, threadPhase, type ListGroupId, type PhaseId, type RowMark } from "./phase";
import { threadLine } from "./present";

export { LIST_GROUPS, MARK_LABEL, type ListGroupId, type RowMark } from "./phase";

/**
 * Where a thread goes (from threadPhase, like everything else that shows its state): 等你处理
 * (an open card, an acceptance, a fired reminder, or a down lead), 进行中 (someone is working,
 * runs/merges/schedules/tasks are open, it waits for a node or PR checks, or awaits wrap-up),
 * 已暂停, 已完成 (done or failed), 已归档.
 */
export const listGroupOf = (t: ThreadView, waiting?: Map<number, QuestionView>): ListGroupId => threadPhase(t, waiting).group;

/** The round mark before a row (the group is the thread's own; kept for the list's call shape). */
export function rowMark(t: ThreadView, group: ListGroupId, waiting?: Map<number, QuestionView>): RowMark {
  const p = threadPhase(t, waiting);
  return p.group === group ? p.mark : MARK_OF_GROUP[group];
}

const MARK_OF_GROUP: Record<ListGroupId, RowMark> = { waiting: "wait", active: "working", idle: "paused", done: "done", archived: "archived" };

/** 已暂停, 已完成 and 已归档 rows are one compact line; 等你处理 and 进行中 keep the two-line row. */
export const isCompactGroup = (g: ListGroupId) => g === "idle" || g === "done" || g === "archived";

/** The status mark of a thread on its own (the open thread's header). */
export const threadMark = (t: ThreadView, waiting?: Map<number, QuestionView>): RowMark => threadPhase(t, waiting).mark;

export interface StepProgress {
  done: number;
  total: number;
  label: string;
}

const progressOf = (done: number, total: number): StepProgress => ({ done, total, label: `${done}/${total}` });

/** Steps done / total ("2/7"). */
export const stepsProgress = (steps: readonly { status: string }[]): StepProgress =>
  progressOf(steps.filter((s) => s.status === "done").length, steps.length);

/** Main tasks done / total ("2/7"), from the plan when the thread carries it; null without a plan. */
export function mainProgress(t: Pick<ThreadView, "main_tasks" | "counts">): StepProgress | null {
  if (t.main_tasks.length) return stepsProgress(t.main_tasks);
  return t.counts.main_total ? progressOf(t.counts.main_done, t.counts.main_total) : null;
}

/** Plan step statuses the checklist knows (the API sends todo / doing / done). */
export type StepStatus = "todo" | "doing" | "done" | "failed" | "skipped";
const STEP_STATUSES: readonly string[] = ["todo", "doing", "done", "failed", "skipped"] satisfies StepStatus[];

/** A step's status as the checklist treats it: anything unknown counts as todo. */
export const stepStatus = (status: string): StepStatus => (STEP_STATUSES.includes(status) ? (status as StepStatus) : "todo");

/**
 * The step being worked on: the first `doing`, else the first not-started one (unknown statuses
 * count as todo); null when nothing is left (all done / failed / skipped, or no plan).
 */
export function currentStep<T extends { status: string }>(steps: readonly T[]): T | null {
  return steps.find((s) => s.status === "doing") ?? steps.find((s) => stepStatus(s.status) === "todo") ?? null;
}

/** The step the thread is at, "第 n/total 步" everywhere: the plan's current one, or by the counts when the thread carries no plan (no title then); null when none is left. */
export function stepAt(t: Pick<ThreadView, "main_tasks" | "counts">): { n: number; total: number; title: string } | null {
  if (t.main_tasks.length) {
    const cur = currentStep(t.main_tasks);
    return cur && { n: t.main_tasks.indexOf(cur) + 1, total: t.main_tasks.length, title: cur.title };
  }
  const { main_done: done, main_total: total } = t.counts;
  return done < total ? { n: done + 1, total, title: "" } : null;
}

/** How many deliverables the thread published (older servers: 1 when it has a newest one). */
export const deliverableCount = (t: Pick<ThreadView, "counts" | "latest_deliverable">): number =>
  t.counts.deliverables ?? (t.latest_deliverable ? 1 : 0);

export type NodeState = "online" | "partial" | "offline" | "none";

/**
 * The nodes the thread's employees run on: all online, some offline, all offline, or none
 * assigned; `label` is the tooltip ("rc-erio 在线 · cvp 离线").
 */
export function threadNodes(t: Pick<ThreadView, "members">): { state: NodeState; nodes: { id: string; name: string; online: boolean }[]; label: string } {
  const by = new Map<string, { id: string; name: string; online: boolean }>();
  for (const m of t.members) if (m.node && !by.has(m.node.id)) by.set(m.node.id, m.node);
  const nodes = [...by.values()];
  if (nodes.length === 0) return { state: "none", nodes, label: $t("还没有分配节点") };
  const up = nodes.filter((n) => n.online).length;
  const state: NodeState = up === nodes.length ? "online" : up === 0 ? "offline" : "partial";
  return { state, nodes, label: nodes.map((n) => $t("{name} {n}", { name: n.name, n: n.online ? $t("在线") : $t("离线") })).join(" · ") };
}

/** When anything last happened in the thread (servers before last_activity_at: its last update or lead reply). */
export function lastActivity(t: ThreadView): string {
  if (t.last_activity_at) return t.last_activity_at;
  const lead = t.lead_last?.at;
  return lead && Date.parse(lead) > Date.parse(t.updated_at) ? lead : t.updated_at;
}

const pinTime = (t: ThreadView) => (t.pinned_at ? Date.parse(t.pinned_at) : 0);
/** Pinned first, newest pin first. */
export const byPin = (a: ThreadView, b: ThreadView): number => pinTime(b) - pinTime(a);
/** The one stable thread order (matches the server): pinned first, then the highest number. Activity never moves a thread. */
export const byPinThenNo = (a: ThreadView, b: ThreadView): number => byPin(a, b) || b.no - a.no;

export interface ListGroup {
  id: ListGroupId;
  label: string;
  items: ThreadView[];
}

/**
 * Every thread in exactly one group, pinned ones first, then the highest number (byPinThenNo); a subthread
 * whose parent is in the same group comes right after its parent (in number order); empty groups
 * are left out.
 */
export function groupThreads(threads: ThreadView[], waiting?: Map<number, QuestionView>): ListGroup[] {
  const by = new Map<ListGroupId, ThreadView[]>();
  for (const t of threads) {
    const g = listGroupOf(t, waiting);
    by.set(g, [...(by.get(g) ?? []), t]);
  }
  return LIST_GROUPS.filter((g) => by.has(g.id)).map((g) => ({ ...g, items: nestSubthreads(by.get(g.id)!.sort(byPinThenNo)) }));
}

/** Puts each subthread right after its parent when the parent is in the list (keeping the list's order otherwise). */
export function nestSubthreads(items: ThreadView[]): ThreadView[] {
  const present = new Set(items.map((t) => t.no));
  const children = new Map<number, ThreadView[]>();
  for (const t of items) {
    if (t.parent_no != null && present.has(t.parent_no)) children.set(t.parent_no, [...(children.get(t.parent_no) ?? []), t]);
  }
  const out: ThreadView[] = [];
  for (const t of items) {
    if (t.parent_no != null && present.has(t.parent_no)) continue;
    out.push(t, ...(children.get(t.no) ?? []).sort((a, b) => a.no - b.no));
  }
  return out;
}

/** How a row sits in its group: a subthread under its parent (nested), one whose parent is elsewhere (shows "#n 的子任务"), or a parent with n subthreads right under it. */
export interface RowNest {
  nested: boolean;
  parentElsewhere: number | null;
  children: number;
}

export function rowNest(t: ThreadView, items: ThreadView[]): RowNest {
  const parentHere = t.parent_no != null && items.some((x) => x.no === t.parent_no);
  return {
    nested: parentHere,
    parentElsewhere: t.parent_no != null && !parentHere ? t.parent_no : null,
    children: items.filter((x) => x.parent_no === t.no).length,
  };
}

/** A thread's subthreads in number order. */
export const subthreadsOf = (threads: ThreadView[], no: number): ThreadView[] =>
  threads.filter((t) => t.parent_no === no).sort((a, b) => a.no - b.no);

const firstLine = (s: string) => s.split("\n").map((l) => l.trim()).find(Boolean) ?? "";

/** Phases whose row line is threadPhase's note. */
const NOTE_PHASES = new Set<PhaseId>(["tasks", "runs", "merging", "scheduled", "bg_tasks", "reading", "lead_queued", "lead_waiting", "lead_down", "finishing", "idle", "lead_idle", "stalled"]);

/**
 * The grey line under a title: what waits on the user; threadPhase's note while runs, merges,
 * schedules or small tasks are open, or the lead reads / queues / waits / is down / finished its
 * round / has to finish the done work; else the lead's latest message (first line), the summary, the brief.
 */
export function rowLine(t: ThreadView, open?: QuestionView): string {
  if (!open && t.counts.waiting > 0 && t.status !== "review") return liveLine(t) || firstLine(threadLine(t));
  if (!open) {
    const p = threadPhase(t);
    if (NOTE_PHASES.has(p.id)) return p.note;
  }
  return firstLine(threadLine(t, open));
}

export interface ListFilter {
  q: string;
  /** Groups to show; empty means all. */
  groups: ListGroupId[];
  /** Only threads that published a deliverable. */
  withDeliverable: boolean;
}

export const NO_FILTER: ListFilter = { q: "", groups: [], withDeliverable: false };

export const filterActive = (f: ListFilter) => f.groups.length > 0 || f.withDeliverable;

/** Search by number, title, summary, brief or the lead's latest message; then the popover's filters. */
export function filterThreads(threads: ThreadView[], f: ListFilter, waiting?: Map<number, QuestionView>): ThreadView[] {
  const q = f.q.trim().toLowerCase().replace(/^#/, "");
  return threads.filter((t) => {
    if (f.withDeliverable && !t.latest_deliverable) return false;
    if (f.groups.length > 0 && !f.groups.includes(listGroupOf(t, waiting))) return false;
    if (!q) return true;
    return String(t.no) === q || [t.title, t.summary, t.brief, t.lead_last?.text ?? ""].some((s) => s.toLowerCase().includes(q));
  });
}

/** "刚刚" / "51分钟" / "3小时" / "1天" / "11月2日" (older than 30 days). */
export function shortAgo(iso: string, now: number = Date.now()): string {
  const t = Date.parse(iso);
  if (!Number.isFinite(t)) return "";
  const m = Math.floor(Math.max(0, now - t) / 60_000);
  if (m < 1) return $t("刚刚");
  if (m < 60) return $t("{m}分钟", { m });
  const h = Math.floor(m / 60);
  if (h < 24) return $t("{h}小时", { h });
  const d = Math.floor(h / 24);
  if (d <= 30) return $t("{d}天", { d });
  const date = new Date(t);
  return $t("{month}月{day}日", { month: date.getMonth() + 1, day: date.getDate() });
}

/** Folded sections of the list ("deliverables" plus the group ids); 已归档 starts folded. */
export type Folded = Record<string, boolean>;

const DEFAULT_FOLDED: Folded = { archived: true };

export const foldedKey = (userId: string) => `at:thread-list-folded:${userId}`;

export function loadFolded(userId: string): Folded {
  const raw = readLocal(foldedKey(userId));
  if (!raw) return { ...DEFAULT_FOLDED };
  try {
    const v = JSON.parse(raw) as unknown;
    if (!v || typeof v !== "object" || Array.isArray(v)) return { ...DEFAULT_FOLDED };
    const out: Folded = { ...DEFAULT_FOLDED };
    for (const [k, b] of Object.entries(v)) if (typeof b === "boolean") out[k] = b;
    return out;
  } catch {
    return { ...DEFAULT_FOLDED };
  }
}

/** Only what differs from the default; the deliverables' depends on where the list is (PanelList), so their choice is always kept. */
export function saveFolded(userId: string, folded: Folded): void {
  const diff = Object.fromEntries(Object.entries(folded).filter(([k, v]) => k === "deliverables" || v !== Boolean(DEFAULT_FOLDED[k])));
  writeLocal(foldedKey(userId), Object.keys(diff).length ? JSON.stringify(diff) : null);
}

/**
 * The thread numbers in the order the panel list shows them: groups in order, filters applied,
 * folded groups skipped. A thread the list hides (folded or filtered out) still gets neighbours:
 * the order is then taken without folds, and failing that without filters.
 */
/** Thread numbers in the order the list shows them (folded groups skipped unless searching). */
export function visibleOrder(threads: ThreadView[], f: ListFilter, waiting?: Map<number, QuestionView>, folded: Folded = {}): number[] {
  return groupThreads(filterThreads(threads, f, waiting), waiting).flatMap((g) => (folded[g.id] && !f.q.trim() ? [] : g.items.map((t) => t.no)));
}

export function listOrder(threads: ThreadView[], no: number, f: ListFilter, waiting?: Map<number, QuestionView>, folded: Folded = {}): number[] {
  const order = (list: ThreadView[], skip: Folded) =>
    groupThreads(list, waiting).flatMap((g) => (skip[g.id] && !f.q.trim() ? [] : g.items.map((t) => t.no)));
  const shown = filterThreads(threads, f, waiting);
  for (const candidate of [order(shown, folded), order(shown, {}), order(threads, {})]) if (candidate.includes(no)) return candidate;
  return [];
}

/** The threads before and after `no` in `order` (null at either end: no wrapping). */
export function neighbours(order: number[], no: number): { prev: number | null; next: number | null } {
  const i = order.indexOf(no);
  if (i < 0) return { prev: null, next: null };
  return { prev: i > 0 ? order[i - 1] : null, next: i < order.length - 1 ? order[i + 1] : null };
}

const pad = (n: number) => String(n).padStart(2, "0");
const WEEKDAYS = [$t("周日"), $t("周一"), $t("周二"), $t("周三"), $t("周四"), $t("周五"), $t("周六")];
const dayStart = (d: Date) => new Date(d.getFullYear(), d.getMonth(), d.getDate()).getTime();

/** "今天 18:00" / "明天 09:00" / "周一 09:00" (within a week) / "11月20日 09:00", local time. */
export function reminderLabel(iso: string, now: number = Date.now()): string {
  const at = new Date(iso);
  if (Number.isNaN(at.getTime())) return "";
  const time = `${pad(at.getHours())}:${pad(at.getMinutes())}`;
  const days = Math.round((dayStart(at) - dayStart(new Date(now))) / 86_400_000);
  if (days === 0) return $t("今天 {time}", { time });
  if (days === 1) return $t("明天 {time}", { time });
  if (days > 1 && days < 7) return `${WEEKDAYS[at.getDay()]} ${time}`;
  return $t("{month}月{day}日 {time}", { month: at.getMonth() + 1, day: at.getDate(), time });
}

export type ReminderPreset = "hour" | "later" | "tomorrow" | "monday";

/**
 * The 添加提醒 choices at `now` (local time): 1 小时后; 今天晚些时候 (18:00, or three hours on
 * once it is past 15:00); 明天上午 9 点; 下周一 9 点 (the coming Monday, a week on when today is Monday).
 */
export function reminderPresets(now: Date = new Date()): { id: ReminderPreset; label: string; at: Date }[] {
  const at = (days: number, hour: number) => new Date(now.getFullYear(), now.getMonth(), now.getDate() + days, hour, 0, 0, 0);
  const evening = at(0, 18);
  const later = evening.getTime() - now.getTime() >= 3 * 3_600_000 ? evening : new Date(now.getTime() + 3 * 3_600_000);
  const toMonday = ((8 - now.getDay()) % 7) || 7;
  return [
    { id: "hour", label: $t("1 小时后"), at: new Date(now.getTime() + 3_600_000) },
    { id: "later", label: $t("今天晚些时候"), at: later },
    { id: "tomorrow", label: $t("明天上午 9 点"), at: at(1, 9) },
    { id: "monday", label: $t("下周一 9 点"), at: at(toMonday, 9) },
  ];
}
