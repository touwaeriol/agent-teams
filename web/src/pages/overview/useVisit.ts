// What changed since the user last looked at a project, and telling the server they have looked.
import { computed, onScopeDispose, ref, shallowReactive, watch } from "vue";
import { projects } from "@/api/actions";
import type { ProjectHome } from "@/api/views";
import { continueVisit, type Visit } from "./logic";

/** Visits by project, for as long as the page is loaded. */
const visits = shallowReactive(new Map<string, Visit>());
/** Forgets them (tests). */
export const resetVisits = () => visits.clear();

/** The tab is in front: what shows there is seen. */
function usePageVisible() {
  const visible = ref(document.visibilityState === "visible");
  const update = () => (visible.value = document.visibilityState === "visible");
  document.addEventListener("visibilitychange", update);
  onScopeDispose(() => document.removeEventListener("visibilitychange", update));
  return visible;
}

/** `settled`: the home as the server last answered (undefined while it is being asked, so an old copy starts no visit). */
export function useVisit(pid: () => string, settled: () => ProjectHome | undefined) {
  const visible = usePageVisible();
  watch(
    [settled, visible],
    ([home, shown]) => {
      if (!home || !shown) return;
      visits.set(pid(), continueVisit(visits.get(pid()), home.changes, Date.now()));
      const newest = home.changes.items[0];
      // A failed one is sent again with the next answer: the server still lists the entry.
      if (newest) void projects.seen(pid(), newest.created_at).catch(() => undefined);
    },
    { immediate: true },
  );
  return computed(() => visits.get(pid()));
}
