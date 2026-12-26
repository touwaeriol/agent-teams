// Cross-project inbox waiting items from `GET /api/me/waiting` (the single server source behind every inbox badge
// in ProjectSidebar, TabBar, NavRail and Inbox.vue). Falls back to unarchived projects' waiting counts only while
// `/api/me/waiting` has not resolved yet (or in legacy unit tests whose stub returns a bare `[]`).
import { computed } from "vue";
import { useMyWaiting, useProjects, useWaitingFor } from "@/api/queries";
import type { WaitingItem, WaitingList } from "@/api/views";
import { inboxBadge, projectsWaiting } from "@/lib/inbox";

const isWaitingList = (v: unknown): v is WaitingList => Boolean(v && typeof v === "object" && !Array.isArray(v) && "items" in v);

export function useInbox() {
  const myWaiting = useMyWaiting();
  const projects = useProjects();
  const hasServerList = computed(() => isWaitingList(myWaiting.data.value));
  const waitingProjects = computed(() => (hasServerList.value ? [] : projectsWaiting(projects.data.value ?? [])));
  const perProject = useWaitingFor(() => waitingProjects.value.map((p) => p.id));
  const fallbackEntries = computed(() => waitingProjects.value.map((project, i) => ({ project, waiting: perProject.value[i]?.data ?? undefined })));

  const items = computed<WaitingItem[]>(() => (isWaitingList(myWaiting.data.value) ? (myWaiting.data.value.items ?? []) : []));
  const loading = computed(() => myWaiting.isLoading.value && !hasServerList.value);
  const count = computed(() => (hasServerList.value ? items.value.length : inboxBadge(fallbackEntries.value)));
  return { items, loading, count };
}
