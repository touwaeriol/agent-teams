// The progress line at the end of a coordinator or lead chat, pure and unit-tested: after the
// user's last message and until the reply shows, what is happening to it (waiting for delivery and
// why, the session starting, thinking, which tool runs), and on after a paragraph said mid-turn while
// the turn goes on. null once it is answered or nothing runs.
import { $t } from "@/i18n";
import type { EmployeeBrief, MessageView } from "@/api/views";
import { isWaking, isWorking, queueReason } from "./live";

export interface ProgressLine {
  text: string;
  spin: boolean;
}

export type ProgressMessage = Pick<MessageView, "role" | "delivered_at" | "meta">;

/** Roles that answer the user: the employee's reply, or the platform's error note in its place. */
const REPLY = new Set<MessageView["role"]>(["leader", "employee", "error"]);

/** The newest user message or reply (system events do not count). */
function latest<M extends ProgressMessage>(messages: M[]): M | null {
  for (let i = messages.length - 1; i >= 0; i--) {
    const m = messages[i];
    if (m.role === "user" || REPLY.has(m.role)) return m;
  }
  return null;
}

/** The user's last message when nothing answered it yet (system events in between do not count). */
export function unanswered<M extends ProgressMessage>(messages: M[]): M | null {
  const m = latest(messages);
  return m?.role === "user" ? m : null;
}

/** A paragraph the employee said mid-turn (meta.segment): the turn goes on after it. */
const segment = (m: ProgressMessage): boolean => m.meta?.segment === true;

/** The tool a status frame's cause names, without the MCP prefix (mcp__platform__open_thread → open_thread). */
export function toolName(cause: string | undefined): string {
  const tool = /^tool_started:(.+)$/.exec(cause ?? "")?.[1] ?? "";
  return tool.replace(/^mcp__.+?__/, "");
}

/** A message the session has not taken yet: only one sent to it (msg_id) and not stamped delivered. */
const waiting = (m: ProgressMessage): boolean => Boolean(m.meta?.msg_id) && !m.delivered_at;

const line = (text: string, spin = true): ProgressLine => ({ text, spin });

function undelivered(e: Pick<EmployeeBrief, "status">): ProgressLine {
  const reason = queueReason(e) || (e.status?.state === "queued" ? $t("会话排队中") : "");
  if (reason) return line($t("已发送，等待送达（{reason}）", { reason }));
  if (isWaking(e)) return line($t("正在启动…"));
  return line($t("已发送，等待送达…"));
}

function working(e: Pick<EmployeeBrief, "status">, streaming: boolean): ProgressLine | null {
  const tool = toolName(e.status?.cause);
  if (tool && isWorking(e)) return line($t("正在调用工具：{tool}", { tool }));
  if (e.status?.state === "queued") return line($t("排队中：{reason}", { reason: queueReason(e) || $t("会话排队中") }));
  return isWorking(e) && !streaming ? line($t("正在思考…")) : null;
}

/**
 * The line for the chat with employee e (the coordinator or a thread's lead), given the chat's messages oldest first.
 * streaming: a draft of its reply is being written (lib/liveDeltas.ts), which shows the progress by itself: no 正在思考….
 */
export function chatProgress(messages: ProgressMessage[], e: Pick<EmployeeBrief, "status" | "node"> | undefined, streaming = false): ProgressLine | null {
  const last = latest(messages);
  if (!last || !e) return null;
  const mid = last.role !== "user";
  if (mid && !segment(last)) return null;
  const sent = !mid && waiting(last);
  if (e.status?.state === "offline" || e.node?.online === false) return line(sent ? $t("已发送，节点离线，恢复后送达") : $t("节点离线，恢复后继续"), false);
  if (e.status?.state === "broken") return line($t("会话出错了，平台会尝试恢复"), false);
  return sent ? undelivered(e) : working(e, streaming);
}
