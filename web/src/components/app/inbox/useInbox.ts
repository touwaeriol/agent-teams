// Cross-project inbox waiting items and count directly from the server (`GET /api/me/waiting`, or
// the server's `ProjectView.waiting` while `/api/me/waiting` has not resolved yet). Never computes counts client-side.
import { computed } from "vue";
import { useMyWaiting, useProjects } from "@/api/queries";
import type { WaitingItem, WaitingList } from "@/api/views";

const isWaitingList = (v: unknown): v is WaitingList => Boolean(v && typeof v === "object" && !Array.isArray(v) && "items" in v);

export function useInbox() {
  const myWaiting = useMyWaiting();
  const projects = useProjects();
  const hasServerList = computed(() => isWaitingList(myWaiting.data.value));
  const items = computed<WaitingItem[]>(() => (isWaitingList(myWaiting.data.value) ? (myWaiting.data.value.items ?? []) : []));
  const loading = computed(() => myWaiting.isLoading.value && !hasServerList.value);
  const count = computed(() =>
    hasServerList.value
      ? items.value.length
      : (projects.data.value ?? []).reduce((n, p) => n + (p.archived ? 0 : p.waiting), 0),
  );
  return { items, loading, count };
}
