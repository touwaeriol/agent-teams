// 收件箱不在任何一个项目里，收不到合并结果的推送：点了“通过并合并”后每 2 秒看一次，合并完说一声。
import { useQueryClient } from "@tanstack/vue-query";
import { computed, onBeforeUnmount, watch } from "vue";
import { waitingKeys } from "@/api/queries";
import type { InboxItem } from "@/lib/inbox";
import { toast } from "@/lib/toast";

export function useMergeWatch(items: () => InboxItem[]) {
  const qc = useQueryClient();
  const merging = computed(() => items().filter((i): i is Extract<InboxItem, { kind: "review" }> => i.kind === "review" && i.thread.pr_state === "accepting"));
  let timer: ReturnType<typeof setInterval> | undefined;
  const stop = () => clearInterval(timer);
  watch(merging, (now, was = []) => {
    for (const i of was) if (!items().some((x) => x.key === i.key)) toast.success(`#${i.thread.no} 已合并`);
    stop();
    if (!now.length) return;
    const keys = [...new Set(now.map((i) => i.project.id))].flatMap(waitingKeys);
    timer = setInterval(() => keys.forEach((queryKey) => void qc.invalidateQueries({ queryKey })), 2000);
  });
  onBeforeUnmount(stop);
}
