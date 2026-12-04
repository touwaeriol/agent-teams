// What waits on the user across projects, as the inbox lists it: the items (lib/inbox.ts inboxItems) of every live
// project with something waiting, and their count. The one number behind every inbox badge (sidebar, TabBar, NavRail)
// and the inbox list itself, so they always agree. Until a project's details arrive its own count stands in for them.
import { computed } from "vue";
import { useProjects, useWaitingFor } from "@/api/queries";
import { inboxBadge, inboxItems, projectsWaiting } from "@/lib/inbox";

export function useInbox() {
  const projects = useProjects();
  const waitingProjects = computed(() => projectsWaiting(projects.data.value ?? []));
  const waiting = useWaitingFor(() => waitingProjects.value.map((p) => p.id));
  const entries = computed(() => waitingProjects.value.map((project, i) => ({ project, waiting: waiting.value[i]?.data ?? undefined })));
  const items = computed(() => inboxItems(entries.value));
  const loading = computed(() => projects.isLoading.value || waiting.value.some((q) => q.isLoading));
  const count = computed(() => inboxBadge(entries.value));
  return { items, loading, count };
}
