// All tasks of a group (a milestone's, or those without one): the page leaves out the ones that ended long ago, so they are
// asked for when they are to be seen or picked.
import { useQueryClient } from "@tanstack/vue-query";
import { computed, toValue, type MaybeRefOrGetter } from "vue";
import { fetchMilestoneThreads, keys, NO_MILESTONE, useMilestoneThreads } from "@/api/queries";
import type { ThreadView } from "@/api/views";
import { liveThreads, type MilestoneGroup } from "./milestones";

const midOf = (g: MilestoneGroup) => g.milestone?.id ?? NO_MILESTONE;
const isCut = (g: MilestoneGroup) => g.total > g.threads.length;

/** `wanted`: they are on screen. Until they are here, `threads` is what the page has. */
export function useWholeGroup(pid: MaybeRefOrGetter<string>, group: MaybeRefOrGetter<MilestoneGroup>, wanted: () => boolean) {
  const cut = computed(() => isCut(toValue(group)));
  const all = useMilestoneThreads(pid, () => midOf(toValue(group)), () => wanted() && cut.value);
  const whole = computed(() => !cut.value || Boolean(all.data.value));
  const threads = computed(() => (cut.value && all.data.value ? liveThreads(all.data.value) : toValue(group).threads));
  return { threads, whole, loading: computed(() => cut.value && all.isLoading.value) };
}

/** The same once, for an action on all of them. */
export function useFetchGroup(pid: () => string) {
  const qc = useQueryClient();
  return async (g: MilestoneGroup): Promise<ThreadView[]> => {
    if (!isCut(g)) return g.threads;
    const [of, mid] = [pid(), midOf(g)];
    return liveThreads(await qc.fetchQuery({ queryKey: keys.milestoneThreads(of, mid), queryFn: () => fetchMilestoneThreads(of, mid), staleTime: 5_000 }));
  };
}
