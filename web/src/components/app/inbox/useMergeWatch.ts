// Inbox sits outside any single project's SSE stream: when the user clicks "通过并合并" on an acceptance card here,
// poll the accepting thread and `/api/me/waiting` every 2s until the merge settles, then toast.
import { useQueryClient } from "@tanstack/vue-query";
import { computed, onBeforeUnmount, watch } from "vue";
import { keys, waitingKeys } from "@/api/queries";
import type { ThreadView, WaitingItem } from "@/api/views";
import { $t } from "@/i18n";
import { toast } from "@/lib/toast";

export function useMergeWatch(items: () => WaitingItem[]) {
  const qc = useQueryClient();
  const accepting = computed(() =>
    items().filter((i) => {
      if (i.kind !== "acceptance") return false;
      const t = qc.getQueryData<ThreadView>(keys.thread(i.conversation_id));
      return t?.pr_state === "accepting";
    }),
  );
  let timer: ReturnType<typeof setInterval> | undefined;
  const stop = () => clearInterval(timer);

  watch(accepting, (now, was = []) => {
    for (const i of was) {
      if (!items().some((x) => x.id === i.id) && i.thread_no !== null) {
        toast.success($t("#{no} 已合并", { no: i.thread_no }));
      }
    }
    stop();
    if (!now.length) return;
    const queryKeys = [
      keys.myWaiting,
      ...now.map((i) => keys.thread(i.conversation_id)),
      ...[...new Set(now.map((i) => i.project_id))].flatMap(waitingKeys),
    ];
    timer = setInterval(() => queryKeys.forEach((queryKey) => void qc.invalidateQueries({ queryKey })), 2000);
  });

  onBeforeUnmount(stop);
}
