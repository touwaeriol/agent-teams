// Cross-project inbox waiting items and count from `GET /api/me/waiting`. When connected to an older server
// without `/api/me/waiting` (404), falls back to per-project `GET /api/projects/{pid}/waiting` via `useWaitingFor`.
import { computed } from "vue";
import { useMyWaiting, useProjects, useWaitingFor } from "@/api/queries";
import type { WaitingItem, WaitingList } from "@/api/views";
import { waitingItemsOf } from "@/lib/inbox";
import { addressMissing } from "@/lib/oldServer";

const isWaitingList = (v: unknown): v is WaitingList => Boolean(v && typeof v === "object" && !Array.isArray(v) && "items" in v);
const isNotFound = (e: unknown): boolean => addressMissing(e) || Boolean(e && typeof e === "object" && (e as { status?: number }).status === 404);

export function useInbox() {
  const myWaiting = useMyWaiting();
  const projects = useProjects();
  const hasServerList = computed(() => isWaitingList(myWaiting.data.value));
  const legacy = computed(() => !hasServerList.value && isNotFound(myWaiting.error.value));
  const waitingProjects = computed(() => (legacy.value ? (projects.data.value ?? []).filter((p) => !p.archived && p.waiting > 0) : []));
  const perProject = useWaitingFor(() => waitingProjects.value.map((p) => p.id));

  const legacyItems = computed<WaitingItem[]>(() =>
    waitingProjects.value
      .flatMap((p, i) => waitingItemsOf(perProject.value[i]?.data, p))
      .sort((a, b) => b.at.localeCompare(a.at)),
  );
  const items = computed<WaitingItem[]>(() =>
    hasServerList.value ? (myWaiting.data.value?.items ?? []) : legacy.value ? legacyItems.value : [],
  );
  const loading = computed(() =>
    legacy.value ? projects.isLoading.value || perProject.value.some((q) => q.isLoading) : myWaiting.isLoading.value && !hasServerList.value,
  );
  const error = computed<unknown>(() =>
    legacy.value
      ? (projects.error.value ?? perProject.value.find((q) => q.error)?.error ?? null)
      : !hasServerList.value
        ? (myWaiting.error.value ?? null)
        : null,
  );
  const count = computed(() => {
    if (hasServerList.value) return items.value.length;
    if (legacy.value) {
      return waitingProjects.value.reduce(
        (n, p, i) => n + (perProject.value[i]?.data ? waitingItemsOf(perProject.value[i]?.data, p).length : p.waiting),
        0,
      );
    }
    return (projects.data.value ?? []).reduce((n, p) => n + (p.archived ? 0 : p.waiting), 0);
  });
  const retry = () => (legacy.value ? Promise.all([projects.refetch(), ...perProject.value.map((q) => q.refetch())]) : myWaiting.refetch());
  return { items, loading, error, count, retry };
}
