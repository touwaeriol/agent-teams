// Whether the coordinator is splitting the project's goal (or its tasks) into milestones right now.
import { computed, ref, watch, type MaybeRefOrGetter, toValue } from "vue";
import { useRouter } from "vue-router";
import { conversations } from "@/api/actions";
import { useAction } from "@/api/mutations";
import { useCoordinator, useMilestones, useProject } from "@/api/queries";
import type { ProjectView, ThreadView } from "@/api/views";
import { $t } from "@/i18n";
import { isWorking } from "@/lib/live";
import { useNow } from "@/lib/useNow";
import { liveThreads } from "./milestones";

/** A project this young has just been handed to its coordinator, whose session may still be starting. */
export const STARTING_MS = 2 * 60_000;
export const justCreated = (p: Pick<ProjectView, "created_at"> | undefined, now: number): boolean => Boolean(p) && now - Date.parse(p!.created_at) < STARTING_MS;

/** The coordinator is at work, or waits for a slot to start. */
function useCoordinatorBusy(pid: MaybeRefOrGetter<string>) {
  const coordinator = useCoordinator(pid);
  const busy = computed(() => {
    const employee = coordinator.data.value?.employee;
    return Boolean(employee && (isWorking(employee) || employee.status?.state === "queued"));
  });
  return { coordinator, busy };
}

/** A new project with a goal and nothing else yet, whose coordinator is at work on it (or about to be). */
export function useSplitting(pid: MaybeRefOrGetter<string>, threads: MaybeRefOrGetter<ThreadView[]>) {
  const project = useProject(pid);
  const { busy } = useCoordinatorBusy(pid);
  const list = useMilestones(pid);
  const untouched = computed(() => Boolean(project.data.value?.goal) && list.data.value?.state === "none" && !liveThreads(toValue(threads)).length);
  const now = useNow(() => untouched.value && !busy.value && justCreated(project.data.value, Date.now()));
  return computed(() => untouched.value && (busy.value || justCreated(project.data.value, now.value)));
}

/** 让统筹整理里程碑: my message to the coordinator (docs/v2/redesign.md), then its chat; `asked` until it went through a turn. */
export function useAskForMilestones(pid: MaybeRefOrGetter<string>) {
  const { coordinator, busy } = useCoordinatorBusy(pid);
  const router = useRouter();
  const asked = ref(false);
  watch(busy, (now, before) => before && !now && (asked.value = false));
  const send = useAction(() => conversations.send(coordinator.data.value?.conversation_id ?? "", $t("请整理这个项目的里程碑：对照项目目标和现有任务，拆成 2 到 5 个里程碑，每个写清做到什么算完成，把现有任务归进去。拆好先给我确认，不要因此开新任务或改动进行中的任务。")), {
    success: $t("已告诉统筹，整理好后会请你确认"),
    onSuccess: () => {
      asked.value = true;
      void router.push(`/projects/${toValue(pid)}`);
    },
  });
  return { asked, send, ready: computed(() => Boolean(coordinator.data.value)) };
}
