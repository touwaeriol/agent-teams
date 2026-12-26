<script setup lang="ts">
// A project's tasks by milestone, on its home and in the coordinator's panel (`compact`): being split, a draft to confirm,
// confirmed (each opens into its tasks), or, in an older project without milestones, the tasks by state.
// 编辑 edits in place; the compact list only asks for it (`edit`), its caller opens the home with ?edit=1.
import { $t } from "@/i18n";
import { Flag } from "lucide-vue-next";
import { computed, nextTick, ref, watch } from "vue";
import { useQueryClient } from "@tanstack/vue-query";
import { useRouter } from "vue-router";
import { errorText } from "@/api/mutations";
import { fetchMilestoneThreads, keys, useArchivedThreads, useMilestones } from "@/api/queries";
import type { ThreadView, WaitingItem } from "@/api/views";
import Callout from "@/components/common/Callout.vue";
import Loading from "@/components/common/Loading.vue";
import Spinner from "@/components/common/Spinner.vue";
import { groupThreads } from "@/lib/threadList";
import { toast } from "@/lib/toast";
import { filterTasks, groupByMilestone, liveThreads, type MilestoneGroup, type TaskFilter } from "./milestones";
import MilestoneEditor from "./MilestoneEditor.vue";
import MilestoneGroupRow from "./MilestoneGroupRow.vue";
import TaskFilters from "./TaskFilters.vue";
import TaskOverlays from "./TaskOverlays.vue";
import TaskRow from "./TaskRow.vue";
import { useAskForMilestones, useSplitting } from "./useSplitting";
import { provideTaskList } from "./useTaskList";

/** `selectable`: several tasks can be picked; the page then has the places SELECTION_TOP and SELECTION_BOTTOM for the bar, and `picking` says when it shows.
 * `waiting`: what waits on the user (the home's or GET /waiting's items), to say it under the task it blocks. */
const props = withDefaults(defineProps<{ pid: string; threads: ThreadView[]; waiting?: WaitingItem[]; compact?: boolean; selectable?: boolean }>(), { waiting: () => [] });
const emit = defineEmits<{ open: [no: number]; edit: [] }>();
const editing = defineModel<boolean>("editing", { default: false });
const picking = defineModel<boolean>("picking", { default: false });
const router = useRouter();

const query = useMilestones(() => props.pid);
const list = computed(() => query.data.value);
const splitting = useSplitting(() => props.pid, () => props.threads);
const ask = useAskForMilestones(() => props.pid);

const filter = ref<TaskFilter>("all");
const live = computed(() => liveThreads(props.threads));
const archived = useArchivedThreads(() => props.pid, () => filter.value === "archived");
/** The tasks listed now: the archived ones only under their filter, which asks for them. */
const listed = computed(() => (filter.value === "archived" ? (archived.data.value ?? []) : live.value));
const groups = computed(() => groupByMilestone(list.value?.items ?? [], listed.value));
const byState = computed(() => groupThreads(filterTasks(listed.value, filter.value)));
const waitingOn = computed(() => new Map(props.waiting.flatMap((w) => (w.thread_no == null ? [] : [[w.thread_no, w] as const])).reverse()));

// What the user opened or closed; the others follow the milestone under way.
const toggled = ref(new Map<string, boolean>());
watch(() => props.pid, () => (toggled.value = new Map()));
const keyOf = (g: MilestoneGroup) => g.milestone?.id ?? "";
const isExpanded = (g: MilestoneGroup) => toggled.value.get(keyOf(g)) ?? g.milestone?.status === "doing";
const setExpanded = (g: MilestoneGroup, on: boolean) => (toggled.value = new Map(toggled.value).set(keyOf(g), on));

const startEdit = () => (props.compact ? emit("edit") : void (editing.value = true));

// Picking, menus and actions on the tasks (useTaskList).
const qc = useQueryClient();
const root = ref<HTMLElement | null>(null);
/** Every task of a group that is not archived (or is, under that filter): the older ones are fetched first. */
async function tasksOf(g: MilestoneGroup): Promise<ThreadView[]> {
  const m = g.milestone;
  if (!m || filter.value === "archived" || m.tasks_total - (m.tasks_archived ?? 0) <= g.threads.length) return g.threads;
  const all = await qc.fetchQuery({ queryKey: keys.milestoneThreads(props.pid, m.id), queryFn: () => fetchMilestoneThreads(props.pid, m.id), staleTime: 5_000 });
  return liveThreads(all);
}
const reach = <T,>(tasks: Promise<T>) => tasks.catch((e: unknown) => (toast.error(errorText(e)), null));
const BY_STATE = "state";
const tasks = provideTaskList({
  pid: () => props.pid,
  threads: () => listed.value,
  waiting: () => waitingOn.value,
  selectable: () => props.selectable,
  groups: () => (list.value?.state === "ready" ? groups.value.map(keyOf) : [BY_STATE]),
  everything: async () => {
    const all = list.value?.state === "ready" ? (await reach(Promise.all(groups.value.map(tasksOf))))?.flat() : listed.value;
    return filterTasks(all ?? [], filter.value);
  },
  reveal: (found) => {
    if (found.some((t) => !filterTasks([t], filter.value).length)) filter.value = "all";
    for (const g of groups.value) if (found.some((t) => t.milestone_id === g.milestone?.id)) setExpanded(g, true);
  },
  root,
  open: (no) => emit("open", no),
});
watch(() => (list.value?.state === "ready" ? null : byState.value.flatMap((g) => g.items)), (rows) => tasks.show(BY_STATE, rows && { all: listed.value, rows }), { immediate: true });
watch(filter, tasks.clear, { flush: "sync" });
watch(tasks.picking, (on) => (picking.value = on));

async function pick(g: MilestoneGroup, on: boolean) {
  const found = await reach(tasksOf(g));
  if (!found) return;
  if (on) setExpanded(g, true);
  tasks.pickMany(filterTasks(found, filter.value).map((t) => t.no), on);
}
/** 归档已完成的 N 个: one click for many tasks, so it asks first. */
async function tidy(g: MilestoneGroup) {
  const found = await reach(tasksOf(g));
  await nextTick();
  if (found) tasks.act("archive", found.filter((t) => t.status === "done"), true);
}
const EMPTY = "rounded-xl border border-dashed bg-panel/50 p-6 text-center text-[13px] text-muted-foreground";
</script>

<template>
  <Loading v-if="!list && query.isLoading.value" />
  <Callout v-else-if="!list" tone="bad">
    {{ $t("读不到里程碑：{error}", { error: errorText(query.error.value) }) }}
    <button type="button" class="font-medium underline" @click="query.refetch()">{{ $t("重试") }}</button>
  </Callout>

  <section v-else-if="splitting" class="flex flex-col gap-2.5" data-milestone-splitting>
    <h2 class="text-[14px] font-semibold">{{ $t("里程碑") }}</h2>
    <div class="flex flex-col items-start gap-3 rounded-xl border bg-panel p-4">
      <span class="flex items-center gap-2.5 text-[14px] font-semibold"><Spinner decorative class="text-info" />{{ $t("统筹正在按你的目标拆里程碑") }}</span>
      <p class="text-[13px] leading-5 text-muted-foreground">{{ $t("拆好后会出现在这里，并通知你确认。这期间可以离开，也可以继续跟统筹补充要求。") }}</p>
      <el-button size="small" @click="router.push(`/projects/${pid}`)">{{ $t("看统筹在做什么") }}</el-button>
    </div>
  </section>

  <MilestoneEditor v-else-if="list.state === 'draft' || (editing && list.state === 'ready')" :key="`${pid}:${list.state}`" :pid="pid" :list="list" @close="editing = false" />

  <section v-else ref="root" class="flex flex-col gap-2.5" :data-milestone-list="list.state">
    <div class="flex flex-wrap items-center justify-between gap-2">
      <div class="flex items-center gap-2">
        <h2 class="text-[14px] font-semibold">{{ list.state === "ready" ? $t("里程碑") : $t("任务") }}</h2>
        <button v-if="list.state === 'ready'" type="button" class="tap-area rounded-md px-2 py-0.5 text-xs font-medium text-muted-foreground transition-colors hover:bg-raised hover:text-foreground" data-milestone-edit @click="startEdit">{{ $t("编辑") }}</button>
        <span v-else-if="ask.asked.value" class="flex items-center gap-1.5 text-xs text-muted-foreground" data-milestone-asked><Spinner decorative />{{ $t("统筹正在整理里程碑") }}</span>
        <el-button v-else size="small" :loading="ask.send.isPending.value" :disabled="!ask.ready.value" data-milestone-ask @click="ask.send.mutate()"><Flag class="size-3.5" :stroke-width="1.8" /> {{ $t("让统筹整理里程碑") }}</el-button>
      </div>
      <TaskFilters v-if="live.length || list.archived" v-model="filter" :threads="live" :archived="list.archived" class="single:w-[calc(100%+2rem)]" />
    </div>

    <div v-if="list.state === 'ready'" class="divide-y overflow-hidden rounded-xl border bg-panel">
      <MilestoneGroupRow v-for="g in groups" :key="keyOf(g)" :id="keyOf(g)" :pid="pid" :group="g" :filter="filter" :waiting="waitingOn" :compact="compact" :expanded="isExpanded(g)" @update:expanded="(on) => setExpanded(g, on)" @pick="(on) => pick(g, on)" @tidy="tidy(g)" @show-archived="filter = 'archived'" />
    </div>
    <p v-else-if="!listed.length && filter === 'all'" :class="EMPTY">{{ $t("这里还没有任务。直接跟统筹说要做什么就行。") }}</p>
    <p v-else-if="!byState.length" :class="EMPTY">{{ $t("没有符合当前筛选的任务。") }}</p>
    <div v-else class="divide-y overflow-hidden rounded-xl border bg-panel">
      <div v-for="g in byState" :key="g.id" class="flex flex-col">
        <h3 class="bg-raised/45 px-3.5 py-1.5 text-xs font-medium text-muted-foreground">{{ g.label }} · {{ g.items.length }}</h3>
        <div class="divide-y divide-border/60">
          <TaskRow v-for="t in g.items" :key="t.id" :thread="t" :waiting="waitingOn.get(t.no)" :compact="compact" />
        </div>
      </div>
    </div>
    <TaskOverlays />
  </section>
</template>
