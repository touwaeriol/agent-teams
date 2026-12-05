// System events (#105): messages the platform put in a conversation — a schedule or wake-up
// firing, a thread's status, a task or meeting result, a platform check, a deliverable comment —
// stored as role=system, kind=event with a structured meta.event. The chat draws them as one
// compact foldable line (SystemEvent.vue); this file is the single table behind that line and
// the per-page lists of which events a chat shows. Pure, unit-tested.
import type { Component } from "vue";
import {
  AlarmClock,
  Bot,
  CalendarClock,
  CircleHelp,
  FileText,
  GitCommitHorizontal,
  Info,
  KeyRound,
  MessageCircleReply,
  MessageSquareQuote,
  ShieldAlert,
  SquareCheck,
  Users,
} from "lucide-vue-next";
import { $t } from "@/i18n";
import type { EventMeta, EventType, MessageView } from "@/api/views";

export interface EventKind {
  icon: Component;
  label: string;
  /** Tailwind text colour of the icon; default is the row's muted grey. */
  tone?: string;
}

/** The single type table: icon, type name and icon colour of each event type. */
export const EVENT_KINDS: Record<EventType, EventKind> = {
  wake: { icon: AlarmClock, label: $t("定时唤醒"), tone: "text-brand" },
  schedule: { icon: CalendarClock, label: $t("定时任务"), tone: "text-info" },
  thread_status: { icon: GitCommitHorizontal, label: $t("讨论串") },
  answer: { icon: MessageCircleReply, label: $t("卡片回答") },
  task: { icon: SquareCheck, label: $t("任务") },
  meeting: { icon: Users, label: $t("会议") },
  agent: { icon: Bot, label: $t("子代理") },
  check: { icon: ShieldAlert, label: $t("平台检查"), tone: "text-warn" },
  comment: { icon: MessageSquareQuote, label: $t("批注") },
  brief: { icon: FileText, label: $t("任务简报") },
  question: { icon: CircleHelp, label: $t("提问") },
  permission: { icon: KeyRound, label: $t("权限申请") },
  notice: { icon: Info, label: $t("平台") },
};

/** A known type as it is; an unknown one (a newer server) counts as a plain platform notice. */
export const eventType = (type: string): EventType => (Object.hasOwn(EVENT_KINDS, type) ? (type as EventType) : "notice");

/** The table row of a type (an unknown type draws as a notice). */
export const eventKind = (type: string): EventKind => EVENT_KINDS[eventType(type)];

/** The small status tag after the title: label and Tailwind classes. */
const TAG = { ok: "text-ok bg-ok/10", run: "text-info bg-info/10", warn: "text-warn bg-warn/10", bad: "text-bad bg-bad/10", none: "text-muted-foreground bg-raised" };
const STATUSES: Record<string, { label: string; cls: string }> = {
  done: { label: $t("已完成"), cls: TAG.ok },
  completed: { label: $t("已完成"), cls: TAG.ok },
  merged: { label: $t("已合并"), cls: TAG.ok },
  running: { label: $t("运行中"), cls: TAG.run },
  queued: { label: $t("排队中"), cls: TAG.run },
  review: { label: $t("待验收"), cls: TAG.warn },
  waiting: { label: $t("等用户处理"), cls: TAG.warn },
  blocked: { label: $t("受阻"), cls: TAG.warn },
  late: { label: $t("延迟"), cls: TAG.warn },
  timeout: { label: $t("超时"), cls: TAG.warn },
  timed_out: { label: $t("已超时"), cls: TAG.bad },
  failed: { label: $t("失败"), cls: TAG.bad },
  rejected: { label: $t("已拒绝"), cls: TAG.bad },
  cancelled: { label: $t("已取消"), cls: TAG.none },
  archived: { label: $t("已归档"), cls: TAG.none },
};

/** Statuses the user has to act on or look at: a folded group still names them. */
const ATTENTION = new Set(["failed", "rejected", "review", "waiting", "blocked", "timeout"]);

/** A folded group's summary of the statuses that need the user, worst first ("1 条失败"). */
export function groupAttention(messages: Pick<MessageView, "meta">[]): { label: string; cls: string }[] {
  const counts = new Map<string, number>();
  for (const m of messages) {
    const st = eventOf(m)?.status;
    if (st && ATTENTION.has(st)) counts.set(st, (counts.get(st) ?? 0) + 1);
  }
  return [...ATTENTION]
    .filter((st) => counts.has(st))
    .map((st) => ({ label: $t("{n} 条{s}", { n: counts.get(st)!, s: STATUSES[st].label }), cls: STATUSES[st].cls }));
}

/** The tag of a status; an unknown one shows as it is, in grey. */
export const eventStatus = (status: string) => STATUSES[status] ?? { label: status, cls: TAG.none };

/** The event a message carries (meta.event), or null: the message is drawn as it always was. */
export function eventOf(m: Pick<MessageView, "meta">): EventMeta | null {
  const ev = m.meta?.event;
  return ev && typeof ev.type === "string" ? ev : null;
}

/** The chats that draw events, each with its own list. */
export type ChatPage = "coordinator" | "thread" | "session";

/**
 * The display matrix: the events each chat shows. The rest are already on a card or panel there
 * (questions, tasks, meetings, answers) or talk to agents only (briefs, permission requests).
 */
export const PAGE_EVENTS: Record<ChatPage, ReadonlySet<EventType>> = {
  coordinator: new Set(["wake", "schedule", "thread_status", "check", "comment", "notice"]),
  thread: new Set(["wake", "schedule", "thread_status", "agent", "check", "comment", "notice"]),
  session: new Set(["wake", "schedule", "notice"]),
};

/** Whether a page shows an event (by its type, an unknown one taken as a notice). */
export const pageShows = (ev: EventMeta, page: ChatPage): boolean => PAGE_EVENTS[page].has(eventType(ev.type));

/** Whether a chat shows this message as far as events go: a message that is not an event always passes. */
export function eventShown(m: Pick<MessageView, "meta">, page: ChatPage): boolean {
  const ev = eventOf(m);
  return !ev || pageShows(ev, page);
}

/** Where an event links to once unfolded: the thread, the deliverable. */
export function eventLinks(ev: EventMeta, pid: string): { label: string; to: string }[] {
  const out: { label: string; to: string }[] = [];
  if (ev.ref?.thread_no != null) out.push({ label: $t("查看讨论串"), to: `/projects/${pid}/threads/${ev.ref.thread_no}` });
  if (ev.ref?.deliverable_id) out.push({ label: $t("查看交付物"), to: `/projects/${pid}/deliverables/${ev.ref.deliverable_id}` });
  return out;
}

/** Unfolding a group: the type icons it holds (first appearance, at most `max`). */
export function groupIcons(messages: Pick<MessageView, "meta">[], max = 4): Component[] {
  const icons = new Set<Component>();
  for (const m of messages) {
    const ev = eventOf(m);
    if (ev) icons.add(eventKind(ev.type).icon);
    if (icons.size >= max) break;
  }
  return [...icons];
}
