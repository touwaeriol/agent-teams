// The pending-cards tray above a chat's message box: which cards wait for the user, what kind
// each is, which one the pager shows after the list changes, a plan's summary, and the
// coordinator's per-thread counts of the other cards waiting in the project.
import { $t } from "@/i18n";
import type { QuestionView } from "@/api/views";
import { askerTitle } from "@/components/app/cards/variant";

export type TrayKind = "ask" | "approval" | "plan" | "server_git";

/** Open cards for the user in one chat, oldest first (same rule as the inbox), plus credential confirmations. */
export function pendingCards(list: QuestionView[] | undefined): QuestionView[] {
  return (list ?? [])
    .filter((q) => q.status === "open" && (q.audience === "user" || Boolean(q.detail?.server_git)))
    .sort((a, b) => a.created_at.localeCompare(b.created_at));
}

export function trayKind(q: QuestionView): TrayKind {
  if (q.detail?.server_git) return "server_git";
  if (q.kind !== "approval") return "ask";
  return q.detail?.tool_name === "ExitPlanMode" ? "plan" : "approval";
}

/** Credential confirmations have no place in the chat: nothing to locate. */
export const locatable = (q: QuestionView) => trayKind(q) !== "server_git";

/** Who asks, for the tray's chips: 组长提问 / dev-3 请求权限 / dev-2 的计划 / dev-3 凭据确认; `speaker` names the chat's own asker (员工 in a session, the coordinator's name). */
export function trayLabel(q: QuestionView, lead?: string, speaker?: string): string {
  const kind = trayKind(q);
  if (kind === "server_git") return $t("{asker} 凭据确认", { asker: q.asker });
  if (kind === "plan") return $t("{asker} 的计划", { asker: q.asker });
  if (speaker && q.kind === "question" && q.asker === lead) return $t("{asker} 提问", { asker: speaker });
  return askerTitle(q, lead);
}

/** Distinct labels in card order (the tray's chips). */
export const trayLabels = (cards: QuestionView[], lead?: string, speaker?: string) => [...new Set(cards.map((q) => trayLabel(q, lead, speaker)))];

/**
 * The card the pager shows after the list changes: the same card while it is still open; once it
 * is answered (gone), the one that moved into its place, so answering steps to the next card.
 */
export function followIndex(cards: QuestionView[], current: string | undefined, index: number): number {
  if (!cards.length) return 0;
  const at = current ? cards.findIndex((q) => q.id === current) : -1;
  if (at >= 0) return at;
  return Math.min(Math.max(index, 0), cards.length - 1);
}

/** A plan's top-level list items (its steps) and, without a list, its first line. */
export function planSummary(plan: string): { steps: number; first: string } {
  const all = plan.split("\n").flatMap((l) => {
    const m = /^(\s*)(?:\d+[.)]|[-*+])\s+(?:\[[ xX]\]\s+)?(.+)$/.exec(l);
    return m ? [{ indent: m[1].length, text: m[2].trim() }] : [];
  });
  const top = Math.min(...all.map((i) => i.indent));
  const items = all.filter((i) => i.indent === top).map((i) => i.text);
  if (items.length) return { steps: items.length, first: items[0] };
  const line = plan.split("\n").find((l) => l.trim()) ?? "";
  return { steps: 0, first: line.replace(/^#+\s*/, "").trim() };
}

/** The plan text of an ExitPlanMode card. */
export const planOf = (q: QuestionView) => (typeof q.detail?.input?.plan === "string" ? q.detail.input.plan : "");

/** Cards waiting for the user in the project's other chats, counted per thread (the coordinator's own excluded). */
export function othersByThread(questions: QuestionView[] | undefined, own: string | undefined): { no: number; count: number }[] {
  const counts = new Map<number, number>();
  for (const q of questions ?? []) {
    if (q.audience !== "user" || q.status !== "open" || q.conversation_id === own || q.thread_no == null) continue;
    counts.set(q.thread_no, (counts.get(q.thread_no) ?? 0) + 1);
  }
  return [...counts].map(([no, count]) => ({ no, count })).sort((a, b) => b.count - a.count || b.no - a.no);
}
