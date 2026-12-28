<script setup lang="ts">
// A project's tasks by milestone, on its home and in the coordinator's panel (`compact`): being split, a draft to confirm,
// confirmed (each opens into its tasks), or, in an older project without milestones, the tasks by state.
// 编辑 edits in place; the compact list only asks for it (`edit`), its caller opens the home with ?edit=1.
import { $t } from "@/i18n";
import { Flag } from "lucide-vue-next";
import { computed, nextTick, onBeforeUnmount, ref, watch } from "vue";
import { useRouter } from "vue-router";
import { errorText } from "@/api/mutations";
import { useArchivedThreads, useMilestones } from "@/api/queries";
import type { ThreadView, WaitingItem } from "@/api/views";
import Callout from "@/components/common/Callout.vue";
import Loading from "@/components/common/Loading.vue";
import Spinner from "@/components/common/Spinner.vue";
import { groupThreads } from "@/lib/threadList";
import { toast } from "@/lib/toast";
import { filterGroups, filterTasks, groupByMilestone, isDone, liveThreads, taskTotals, type MilestoneGroup, type TaskFilter } from "./milestones";
import DoneFold from "./DoneFold.vue";
import MilestoneEditor from "./MilestoneEditor.vue";
import MilestoneGroupRow from "./MilestoneGroupRow.vue";
import TaskFilters from "./TaskFilters.vue";
import TaskOverlays from "./TaskOverlays.vue";
import TaskRow from "./TaskRow.vue";
import { DONE_SHOWN, foldDone } from "./taskSelect";
import { useAskForMilestones, useSplitting } from "./useSplitting";
import { provideTaskList } from "./useTaskList";
import { useFetchGroup, useWholeGroup } from "./useWholeGroup";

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
const totals = computed(() => taskTotals(list.value, live.value));
const ready = computed(() => list.value?.state === "ready");
/** How many there are; the archived ones are always all here. */
const total = computed(() => (filter.value === "archived" ? undefined : totals.value.all));
const groups = computed(() => filterGroups(groupByMilestone(list.value?.items ?? [], listed.value, total.value), filter.value));

// Without milestones: one group of every task, shown by state, its finished ones folded like a milestone's.
const single = computed<MilestoneGroup>(() => ({ milestone: null, threads: listed.value, total: total.value ?? listed.value.length }));
const unfolded = ref(false);
const { threads: singleThreads, loading: singleLoading } = useWholeGroup(() => props.pid, single, () => list.value?.state === "none" && (filter.value === "done" || unfolded.value));
const byState = computed(() =>
  groupThreads(filterTasks(singleThreads.value, filter.value)).map((g) => {
    if (g.id !== "done") return { ...g, count: g.items.length, hidden: 0 };
    const { rows, hidden } = foldDone(g.items, unfolded.value || filter.value === "done", totals.value.done);
    return { ...g, items: rows, count: totals.value.done, hidden };
  }),
);
const nothing = computed(() => !(ready.value ? groups.value : byState.value).length);
/** The finished tasks fold, or can be folded again. */
const foldable = (g: { id: string; items: ThreadView[]; hidden: number }) => filter.value === "all" && g.id === "done" && (g.hidden > 0 || g.items.filter(isDone).length > DONE_SHOWN);
const waitingOn = computed(() => new Map(props.waiting.flatMap((w) => (w.thread_no == null ? [] : [[w.thread_no, w] as const])).reverse()));

// What the user opened or closed; the others follow the milestone under way.
const toggled = ref(new Map<string, boolean>());
watch(() => props.pid, () => {
  toggled.value = new Map();
  unfolded.value = false;
});
const keyOf = (g: MilestoneGroup) => g.milestone?.id ?? "";
const isExpanded = (g: MilestoneGroup) => toggled.value.get(keyOf(g)) ?? g.milestone?.status === "doing";
const setExpanded = (g: MilestoneGroup, on: boolean) => (toggled.value = new Map(toggled.value).set(keyOf(g), on));

const editorOpen = computed(() => list.value?.state === "draft" || (editing.value && ready.value));
const startEdit = () => (props.compact ? emit("edit") : void (editing.value = true));

// Picking, menus and actions on the tasks (useTaskList).
const root = ref<HTMLElement | null>(null);
const tasksOf = useFetchGroup(() => props.pid);
const reach = <T,>(tasks: Promise<T>) => tasks.catch((e: unknown) => (toast.error(errorText(e)), null));
const BY_STATE = "state";
const tasks = provideTaskList({
  pid: () => props.pid,
  threads: () => listed.value,
  waiting: () => waitingOn.value,
  visible: () => Boolean(list.value) && !splitting.value && !editorOpen.value,
  keeps: (t) => filterTasks([t], filter.value).length > 0,
  selectable: () => props.selectable,
  groups: () => (ready.value ? groups.value.map(keyOf) : [BY_STATE]),
  everything: async () => {
    const all = await reach(Promise.all((ready.value ? groups.value : [single.value]).map(tasksOf)));
    return filterTasks(all?.flat() ?? [], filter.value);
  },
  reveal: (found) => {
    if (found.some((t) => !filterTasks([t], filter.value).length)) filter.value = "all";
    for (const g of groups.value) if (found.some((t) => t.milestone_id === g.milestone?.id)) setExpanded(g, true);
  },
  root,
  open: (no) => emit("open", no),
});
watch(() => (ready.value ? null : { all: singleThreads.value, rows: byState.value.flatMap((g) => g.items) }), (shown) => tasks.show(BY_STATE, shown), { immediate: true });
watch(filter, tasks.clear, { flush: "sync" });
watch(tasks.picking, (on) => (picking.value = on), { flush: "sync" });
onBeforeUnmount(() => (picking.value = false));

const pick = (g: MilestoneGroup, on: boolean) =>
  tasks.ifStill(reach(tasksOf(g)), (found) => {
    if (!found) return;
    if (on) setExpanded(g, true);
    tasks.pickMany(filterTasks(found, filter.value).map((t) => t.no), on);
  });
async function fetched(g: MilestoneGroup) {
  const found = await reach(tasksOf(g));
  await nextTick(); // the group has said what it holds now: subtasks taken along are looked up there
  return found;
}
const tidy = (g: MilestoneGroup) => tasks.ifStill(fetched(g), (found) => found && void tasks.act("archive", found.filter((t) => t.status === "done"), false));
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

  <MilestoneEditor v-else-if="editorOpen" :key="`${pid}:${list.state}`" :pid="pid" :list="list" @close="editing = false" />

  <section v-else ref="root" class="flex flex-col gap-2.5" :data-milestone-list="list.state">
    <div class="flex flex-wrap items-center justify-between gap-2">
      <div class="flex items-center gap-2">
        <h2 class="text-[14px] font-semibold">{{ ready ? $t("里程碑") : $t("任务") }}</h2>
        <button v-if="ready" type="button" class="tap-area rounded-md px-2 py-0.5 text-xs font-medium text-muted-foreground transition-colors hover:bg-raised hover:text-foreground" data-milestone-edit @click="startEdit">{{ $t("编辑") }}</button>
        <span v-else-if="ask.asked.value" class="flex items-center gap-1.5 text-xs text-muted-foreground" data-milestone-asked><Spinner decorative />{{ $t("统筹正在整理里程碑") }}</span>
        <el-button v-else size="small" :loading="ask.send.isPending.value" :disabled="!ask.ready.value" data-milestone-ask @click="ask.send.mutate()"><Flag class="size-3.5" :stroke-width="1.8" /> {{ $t("让统筹整理里程碑") }}</el-button>
      </div>
      <TaskFilters v-if="totals.all || list.archived" v-model="filter" :threads="live" :totals="totals" :archived="list.archived" class="single:w-[calc(100%+2rem)]" />
    </div>

    <div v-if="ready && !nothing" class="divide-y overflow-hidden rounded-xl border bg-panel">
      <MilestoneGroupRow v-for="g in groups" :key="keyOf(g)" :id="keyOf(g)" :pid="pid" :group="g" :filter="filter" :waiting="waitingOn" :compact="compact" :expanded="isExpanded(g)" @update:expanded="(on) => setExpanded(g, on)" @pick="(on) => pick(g, on)" @tidy="tidy(g)" @show-archived="filter = 'archived'" />
    </div>
    <p v-else-if="!totals.all && filter === 'all'" :class="EMPTY">{{ $t("这里还没有任务。直接跟统筹说要做什么就行。") }}</p>
    <Loading v-else-if="nothing && (singleLoading || archived.isLoading.value)" />
    <p v-else-if="nothing" :class="EMPTY">{{ $t("没有符合当前筛选的任务。") }}</p>
    <div v-else class="divide-y overflow-hidden rounded-xl border bg-panel">
      <div v-for="g in byState" :key="g.id" class="flex flex-col">
        <h3 class="bg-raised/45 px-3.5 py-1.5 text-xs font-medium text-muted-foreground">{{ g.label }} · {{ g.count }}</h3>
        <div class="divide-y divide-border/60">
          <TaskRow v-for="t in g.items" :key="t.id" :thread="t" :waiting="waitingOn.get(t.no)" :compact="compact" />
          <DoneFold v-if="foldable(g)" v-model="unfolded" :hidden="g.hidden" />
        </div>
      </div>
    </div>
    <TaskOverlays />
  </section>
</template>
