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

/** Cards waiting for the user in the project's other chats, counted per thread with the one to land on (the coordinator's own excluded). */
export function othersByThread(questions: QuestionView[] | undefined, own: string | undefined): { no: number; count: number; card: QuestionView | undefined }[] {
  const others = (questions ?? []).filter((q) => q.conversation_id !== own);
  return [...cardsByThread(others)]
    .map(([no, cards]) => ({ no, count: cards.length, card: landingCard(cards) }))
    .sort((a, b) => b.count - a.count || b.no - a.no);
}

/**
 * The card the locate arrow goes to next: going up (to older cards) from `from`, wrapping from the
 * oldest back to the newest; without `from` (or once it is gone) the newest. Skips what is not in
 * the chat. -1 when nothing can be located.
 */
export function nextUp(cards: QuestionView[], from?: string): number {
  const at = from ? cards.findIndex((q) => q.id === from) : -1;
  for (let step = 1; step <= cards.length; step += 1) {
    const i = (((at < 0 ? cards.length : at) - step) % cards.length + cards.length) % cards.length;
    if (locatable(cards[i])) return i;
  }
  return -1;
}

/** The card an entry (sidebar badge, thread row, coordinator) lands on: the newest open card for the user that is in a chat. */
export function landingCard(questions: QuestionView[] | undefined): QuestionView | undefined {
  const cards = pendingCards(questions).filter((q) => q.audience === "user");
  return cards[nextUp(cards)];
}

/** Open cards for the user per thread, oldest first: the thread list's 去处理 targets and counts. */
export function cardsByThread(questions: QuestionView[] | undefined): Map<number, QuestionView[]> {
  const map = new Map<number, QuestionView[]>();
  for (const q of pendingCards(questions)) {
    if (q.audience !== "user" || q.thread_no == null) continue;
    map.set(q.thread_no, [...(map.get(q.thread_no) ?? []), q]);
  }
  return map;
}

/** Where a card is in the app, as a link that scrolls to it (?card=, lib/jump useJumpQuery): its thread, a session's page or the coordinator chat. */
export function cardLink(q: Pick<QuestionView, "id" | "thread_no">, project: { id: string; kind?: string }): { path: string; query: { card: string } } {
  const path = project.kind === "session" ? `/sessions/${project.id}` : q.thread_no != null ? `/projects/${project.id}/threads/${q.thread_no}` : `/projects/${project.id}`;
  return { path, query: { card: q.id } };
}
