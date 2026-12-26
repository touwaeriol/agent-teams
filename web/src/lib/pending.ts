// Cards waiting for the user in a chat and how to get to them: which ones (the open cards drawn in
// the chat), who asks, the order the chat's 待处理 button steps through them (newest first, then up),
// the card an entry lands on, and the ?card= link that scrolls to one.
import { $t } from "@/i18n";
import type { QuestionView } from "@/api/views";
import { askerTitle } from "@/components/app/cards/variant";
import { chatQuestions } from "./ask";
import { personName } from "@/lib/people";

/** The open cards drawn in one chat (each has its q-<id> anchor), oldest first. */
export function pendingCards(list: QuestionView[] | undefined): QuestionView[] {
  return chatQuestions(list)
    .filter((q) => q.status === "open")
    .sort((a, b) => a.created_at.localeCompare(b.created_at));
}

/** Who asks: 组长提问 / dev-3 请求权限 / dev-2 的计划 / dev-3 凭据确认; `speaker` names the chat's own asker (员工 in a session, the coordinator's name). */
export function cardLabel(q: QuestionView, lead?: string, speaker?: string): string {
  if (q.detail?.server_git) return $t("{asker} 凭据确认", { asker: personName(q.asker) });
  if (q.kind === "approval" && q.detail?.tool_name === "ExitPlanMode") return $t("{asker} 的计划", { asker: personName(q.asker) });
  if (speaker && q.kind === "question" && q.asker === lead) return $t("{asker} 提问", { asker: speaker });
  return askerTitle(q, lead);
}

/** The card the 待处理 button goes to next: the next older one from `from`, wrapping from the oldest to the newest; the newest without `from`. -1 without cards. */
export function nextUp(cards: QuestionView[], from?: string): number {
  if (!cards.length) return -1;
  const at = from ? cards.findIndex((q) => q.id === from) : -1;
  return ((at < 0 ? cards.length : at) - 1 + cards.length) % cards.length;
}

/** The card an entry (sidebar badge, thread row, inbox) lands on: the newest waiting one. */
export function landingCard(questions: QuestionView[] | undefined): QuestionView | undefined {
  const cards = pendingCards(questions);
  return cards[nextUp(cards)];
}

/** Waiting cards per thread, oldest first: the thread list's 去处理 targets and counts. */
export function cardsByThread(questions: QuestionView[] | undefined): Map<number, QuestionView[]> {
  const map = new Map<number, QuestionView[]>();
  for (const q of pendingCards(questions)) {
    if (q.thread_no == null) continue;
    map.set(q.thread_no, [...(map.get(q.thread_no) ?? []), q]);
  }
  return map;
}

/** Where a card is in the app, as a link that scrolls to it (?card=, lib/jump useJumpQuery): its thread, a session's page or the coordinator chat. */
export function cardLink(q: Pick<QuestionView, "id" | "thread_no">, project: { id: string; kind?: string }): { path: string; query: { card: string } } {
  const path = project.kind === "session" ? `/sessions/${project.id}` : q.thread_no != null ? `/projects/${project.id}/threads/${q.thread_no}` : `/projects/${project.id}`;
  return { path, query: { card: q.id } };
}
