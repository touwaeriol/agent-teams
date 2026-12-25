import { conversations } from "@/api/actions";
import { useAction } from "@/api/mutations";
import { keys, threadKeys, waitingKeys } from "@/api/queries";
import type { QuestionView } from "@/api/views";
import { useAnswered } from "@/design/work/waiting";

/** Answers an approval (allow / allow_always / deny + reason) and refreshes the waiting lists and the thread (cid = tid). */
export function useAnswer(cid: () => string, q: () => QuestionView, pid: () => string) {
  const answered = useAnswered();
  return useAction((v: { answer: string; reason?: string }) => conversations.answer(cid(), q().id, v.answer, v.reason), {
    invalidate: () => [keys.questions(cid()), ...waitingKeys(pid()), ...threadKeys(pid(), cid())],
    onSuccess: () => answered?.(q()),
  });
}
