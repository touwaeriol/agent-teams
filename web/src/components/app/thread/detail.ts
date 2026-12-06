// Pure helpers of the thread panel / page (web/src/components/app/ThreadDetail.tsx).
import { $t } from "@/i18n";
import type { MessageView, ThreadView } from "@/api/views";
import { phaseLine, type PhaseInput } from "@/lib/phase";
import { neighbours } from "@/lib/threadList";
import { THREAD_VIEWS, type ThreadViewId } from "../threadMenu";

/** The view a URL segment names (/threads/:no/:tab), or none (just the chat); old 任务 links open 子代理. */
export function detailViewOf(value: unknown): ThreadViewId | null {
  const id = value === "tasks" ? "agents" : value;
  return THREAD_VIEWS.find(([v]) => v === id)?.[0] ?? null;
}

/**
 * The quiet line at the bottom of a thread's chat while it is going: from threadPhase, so it says
 * what the list and the header say (组长这一轮结束了，没有在跑的事 without a spinner once the lead
 * stopped and nothing else is going; 等子代理完成 / 等 CI / 组长在等定时唤醒 while those are open;
 * 组长正在阅读任务 before its first word).
 */
export const typingLine = (thread: PhaseInput): { text: string; spin: boolean } | null => phaseLine(thread);

/** The bar above the message box of a closed thread: what happened and the lifecycle step that undoes it. */
export interface ClosedBar {
  kind: "done" | "archived";
  title: string;
  /** The second, smaller line. */
  sub: string | null;
  step: "reopen" | "unarchive";
  action: string;
}

/** 已归档 (the box is hidden) or 已解决 (the box stays: a message reopens it); a session's done keeps its own hint. */
export function closedBar(t: Pick<ThreadView, "status">, session = false): ClosedBar | null {
  if (t.status === "archived") return { kind: "archived", title: $t("此讨论串已归档"), sub: null, step: "unarchive", action: $t("取消归档") };
  if (t.status !== "done" || session) return null;
  return { kind: "done", title: $t("此讨论串已解决。"), sub: $t("发送一条消息即可重新打开。"), step: "reopen", action: $t("重新打开") };
}

/** The quiet hint above the message box of a done or failed thread (where no closed bar says it). */
export function reopenHint(t: Pick<ThreadView, "status">): string | null {
  return t.status === "done" || t.status === "failed" ? $t("发送消息会重新打开讨论串") : null;
}

/** Expand / collapse button of the detail header. */
export interface ExpandLink {
  to: string;
  label: string;
  collapse?: boolean;
}

/** Where 上一个 / 下一个讨论串 go (null at either end of the list). */
export interface ThreadNav {
  prev: string | null;
  next: string | null;
}

/** The neighbours of `no` in `order`, as routes made by `path`. */
export function threadNav(order: number[], no: number, path: (no: number) => string): ThreadNav {
  const n = neighbours(order, no);
  return { prev: n.prev === null ? null : path(n.prev), next: n.next === null ? null : path(n.next) };
}

/** Who handed the brief to the lead: the user when they opened the thread, else the coordinator. */
export function dispatchSpeaker(openedBy: string): string {
  return openedBy === "user" ? $t("你 → 组长") : $t("统筹 → 组长");
}

/** Lines a collapsed brief shows. */
export const BRIEF_LINES = 6;

/** A brief long enough to fold to its first lines (more lines than shown, or one long paragraph). */
export function briefFoldable(brief: string): boolean {
  const text = brief.trim();
  return text.split("\n").length > BRIEF_LINES || text.length > 320;
}

/** The empty state of a thread's chat: shown until the lead's first message. */
export function leadReading(messages: Pick<MessageView, "role">[], olderPages: boolean): boolean {
  return !olderPages && !messages.some((m) => m.role === "leader");
}
