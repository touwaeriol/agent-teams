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
import { patchThread } from "@/api/events";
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
const ARCHIVE_BACK: Step = { run: api.archive, done: (no) => $t("#{no} 已归档", { no }) };
export const STEPS = {
  resolve: { run: (tid) => api.complete(tid), done: (no) => $t("#{no} 已标记为已解决", { no }), undo: REOPEN },
  archive: { run: api.archive, done: (no) => $t("#{no} 已归档", { no }), undo: UNARCHIVE },
  reopen: REOPEN,
  unarchive: { ...UNARCHIVE, undo: ARCHIVE_BACK },
} satisfies Record<string, Step>;
export type StepId = keyof typeof STEPS;

const threadKeys = (t: Pick<ThreadView, "id" | "project_id">) => [keys.threads(t.project_id), keys.thread(t.id), ...waitingKeys(t.project_id)];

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

/** Pins or unpins a thread, refreshes its queries and toasts (with 撤销 unless itself an undo). */
export async function pinThread(qc: QueryClient, t: ThreadRef, pinned: boolean, withUndo = true): Promise<boolean> {
  try {
    await api.update(t.id, { pinned });
  } catch (e) {
    toast.error(errorText(e));
    return false;
  }
  threadKeys(t).forEach((queryKey) => void qc.invalidateQueries({ queryKey }));
  const text = pinned ? $t("#{no} 已置顶", { no: t.no }) : $t("#{no} 已取消置顶", { no: t.no });
  toast.success(text, withUndo ? { label: $t("撤销"), onClick: () => void pinThread(qc, t, !pinned, false) } : undefined);
  return true;
}

/** Accepts a review thread (merges PRs in the background; cannot be undone, so callers confirm first). */
export async function acceptThread(qc: QueryClient, t: Pick<ThreadView, "id" | "project_id" | "pr_state" | "merge_error">): Promise<boolean> {
  const before = { pr_state: t.pr_state, merge_error: t.merge_error ?? null };
  await qc.cancelQueries({ queryKey: keys.threads(t.project_id) });
  await qc.cancelQueries({ queryKey: keys.thread(t.id) });
  patchThread(qc, t.project_id, t.id, (cur) => ({ ...cur, pr_state: "accepting", merge_error: null }));
  try {
    const view = await api.accept(t.id);
    if (view && typeof view === "object") patchThread(qc, t.project_id, t.id, (cur) => (cur.pr_state === "accepting" ? { ...cur, ...view } : cur));
    toast.success($t("已开始合并，完成后讨论串会自动更新"));
    return true;
  } catch (e) {
    patchThread(qc, t.project_id, t.id, (cur) => (cur.pr_state === "accepting" ? { ...cur, ...before } : cur));
    toast.error(errorText(e));
    return false;
  } finally {
    threadKeys(t).forEach((queryKey) => void qc.invalidateQueries({ queryKey }));
  }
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
