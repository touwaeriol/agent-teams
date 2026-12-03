// 标记为已解决 / 归档 (and their undo, 重新打开 / 取消归档) of a thread, shared by the header's ✓
// and the ⋯ menu (desktop, narrow and phone headers, list rows). No confirm: the change applies at
// once and the toast offers 撤销, which calls the existing reverse endpoint.
// 已解决 is the thread status done (POST /complete, the user's 标记完成); a message to the lead
// reopens it (server side, unchanged). 归档 (status archived) also ends the thread but takes it
// out of the list; 取消归档 brings it back (done stays done, a running one comes back paused).
import { $t } from "@/i18n";
import { useQueryClient, type QueryClient } from "@tanstack/vue-query";
import { readonly, ref } from "vue";
import { threads as api } from "@/api/actions";
import { errorText } from "@/api/mutations";
import { keys, waitingKeys } from "@/api/queries";
import type { ThreadView } from "@/api/views";
import { toast } from "@/lib/toast";

type ThreadRef = Pick<ThreadView, "id" | "no" | "project_id">;

/** One status change: the call, its toast, and the change that undoes it. */
interface Step {
  run: (tid: string) => Promise<unknown>;
  done: (no: number) => string;
  undo?: Step;
}

const REOPEN: Step = { run: api.reopen, done: (no) => $t("#{no} 已重新打开", { no }) };
const UNARCHIVE: Step = { run: api.unarchive, done: (no) => $t("#{no} 已取消归档", { no }) };
export const STEPS = {
  resolve: { run: (tid) => api.complete(tid), done: (no) => $t("#{no} 已标记为已解决", { no }), undo: REOPEN },
  archive: { run: api.archive, done: (no) => $t("#{no} 已归档", { no }), undo: UNARCHIVE },
  reopen: REOPEN,
  unarchive: UNARCHIVE,
} satisfies Record<string, Step>;
export type StepId = keyof typeof STEPS;

const threadKeys = (t: ThreadRef) => [keys.threads(t.project_id), keys.thread(t.id), ...waitingKeys(t.project_id)];

/** Runs the step, refreshes the thread's queries and toasts (with 撤销 when the step has an undo). Plain async: the undo still works after the header that started it is gone. */
export async function runStep(qc: QueryClient, t: ThreadRef, step: Step): Promise<boolean> {
  try {
    await step.run(t.id);
  } catch (e) {
    toast.error(errorText(e));
    return false;
  }
  threadKeys(t).forEach((queryKey) => void qc.invalidateQueries({ queryKey }));
  const undo = step.undo;
  toast.success(step.done(t.no), undo && { label: $t("撤销"), onClick: () => void runStep(qc, t, undo) });
  return true;
}

/** The thread's lifecycle actions; `pending` is set synchronously, so a double click runs once. `after` runs after a step succeeds. */
export function useThreadLifecycle(thread: () => ThreadRef, after: Partial<Record<StepId, () => void>> = {}) {
  const qc = useQueryClient();
  const pending = ref(false);
  async function run(id: StepId) {
    if (pending.value) return;
    pending.value = true;
    const { id: tid, no, project_id } = thread();
    try {
      if (await runStep(qc, { id: tid, no, project_id }, STEPS[id])) after[id]?.();
    } finally {
      pending.value = false;
    }
  }
  return { pending: readonly(pending), run };
}
