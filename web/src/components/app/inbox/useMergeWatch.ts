// Inbox sits outside any single project's SSE stream: when the user clicks "通过并合并" on an acceptance card here,
// subscribe to QueryCache updates, poll the accepting thread and `/api/me/waiting` every 2s until settled, then toast.
import { useQueryClient } from "@tanstack/vue-query";
import { onBeforeUnmount, ref, watch } from "vue";
import { keys, waitingKeys } from "@/api/queries";
import type { ThreadView, WaitingItem, WaitingView } from "@/api/views";
import { $t } from "@/i18n";
import { toast } from "@/lib/toast";

export function useMergeWatch(items: () => WaitingItem[]) {
  const qc = useQueryClient();
  const cacheTick = ref(0);
  const unsub = qc.getQueryCache().subscribe((ev) => {
    if (ev.type === "updated") cacheTick.value++;
  });

  const cachedThreadOf = (i: WaitingItem): ThreadView | undefined =>
    qc.getQueryData<ThreadView>(keys.thread(i.conversation_id)) ??
    qc.getQueryData<ThreadView[]>(keys.threads(i.project_id))?.find((t) => t.id === i.conversation_id) ??
    qc.getQueryData<WaitingView>(keys.waiting(i.project_id))?.reviews?.find((t) => t.id === i.conversation_id);

  const watching = new Map<string, WaitingItem>();
  let timer: ReturnType<typeof setInterval> | undefined;
  const stop = () => {
    if (timer !== undefined) clearInterval(timer);
    timer = undefined;
  };

  function sync() {
    const current = items();
    for (const i of current) {
      if (i.kind !== "acceptance") continue;
      if (cachedThreadOf(i)?.pr_state === "accepting") watching.set(i.id, i);
    }
    for (const [id, i] of [...watching.entries()]) {
      const t = cachedThreadOf(i);
      const stillInList = current.some((x) => x.id === id);
      if (t?.pr_state === "merged" || t?.status === "done") {
        watching.delete(id);
        if (i.thread_no !== null) toast.success($t("#{no} 已合并", { no: i.thread_no }));
        if (stillInList) void qc.invalidateQueries({ queryKey: keys.myWaiting });
      } else if (!t || t.pr_state !== "accepting") {
        // Failed / reopened / sent back without merging: stop watching without toasting.
        watching.delete(id);
      }
    }
    stop();
    if (!watching.size) return;
    const active = [...watching.values()];
    const threadKeys = active.map((i) => keys.thread(i.conversation_id));
    const listKeys = [keys.myWaiting, ...[...new Set(active.map((i) => i.project_id))].flatMap(waitingKeys)];
    timer = setInterval(() => {
      // Keep refetching watched thread keys even after an auto/pr retry leaves /api/me/waiting and unmounts its card.
      threadKeys.forEach((queryKey) => void qc.invalidateQueries({ queryKey, refetchType: "all" }));
      listKeys.forEach((queryKey) => void qc.invalidateQueries({ queryKey }));
    }, 2000);
  }

  watch([items, cacheTick], sync, { immediate: true });

  onBeforeUnmount(() => {
    unsub();
    stop();
  });
}
