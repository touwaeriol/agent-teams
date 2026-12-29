<script setup lang="ts">
// A project's tasks by milestone, on its home and in the coordinator's panel (`compact`): being split, a draft to confirm,
// confirmed (each opens into its tasks), or, in an older project without milestones, the tasks by state.
// A narrow list (the panel, phones) starts with what is under way and folds the completed milestones into one row.
// 编辑 edits in place; the compact list only asks for it (`edit`), its caller opens the home with ?edit=1.
import { $t } from "@/i18n";
import { ChevronDown, Flag } from "lucide-vue-next";
import { computed, nextTick, onBeforeUnmount, ref, watch } from "vue";
import { useRouter } from "vue-router";
import { errorText } from "@/api/mutations";
import { useArchivedThreads, useMilestones } from "@/api/queries";
import type { ThreadView, WaitingItem } from "@/api/views";
import Callout from "@/components/common/Callout.vue";
import Loading from "@/components/common/Loading.vue";
import Spinner from "@/components/common/Spinner.vue";
import { useSingleColumn } from "@/components/shell/nav";
import { groupThreads } from "@/lib/threadList";
import { toast } from "@/lib/toast";
import { cn } from "@/lib/utils";
import { useProjectUi } from "@/stores/projectUi";
import type { MilestoneListUi } from "@/stores/projectUiState";
import { filterTasks, groupByMilestone, isDone, liveThreads, partitionMilestoneGroups, taskTotals, type MilestoneGroup, type TaskFilter } from "./milestones";
import DoneFold from "./DoneFold.vue";
import MilestoneEditor from "./MilestoneEditor.vue";
import MilestoneGroupRow from "./MilestoneGroupRow.vue";
import MilestoneMark from "./MilestoneMark.vue";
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

// How the user left the list; the home's and the panel's are kept apart.
const { ui, update } = useProjectUi(() => props.pid);
const listId = computed(() => (props.compact ? "panel" : "home"));
const left = computed(() => ui.value.milestones[listId.value]);
const leave = (change: Partial<MilestoneListUi>) => update({ milestones: { [listId.value]: change } });
const filter = computed<TaskFilter>({ get: () => left.value.filter, set: (f) => leave({ filter: f }) });
const live = computed(() => liveThreads(props.threads));
const archived = useArchivedThreads(() => props.pid, () => filter.value === "archived");
/** The tasks listed now: the archived ones only under their filter, which asks for them. */
const listed = computed(() => (filter.value === "archived" ? (archived.data.value ?? []) : live.value));
const totals = computed(() => taskTotals(list.value, live.value));
const ready = computed(() => list.value?.state === "ready");
/** How many there are; the archived ones are always all here. */
const total = computed(() => (filter.value === "archived" ? undefined : totals.value.all));
const groups = computed(() => groupByMilestone(list.value?.items ?? [], listed.value, total.value));

// Without milestones: one group of every task, shown by state, its finished ones folded like a milestone's.
const single = computed<MilestoneGroup>(() => ({ milestone: null, threads: listed.value, total: total.value ?? listed.value.length }));
const BY_STATE = "state";
const isUnfolded = (key: string) => left.value.unfolded[key] ?? false;
const setUnfolded = (key: string, on: boolean) => leave({ unfolded: { [key]: on } });
const { threads: singleThreads, loading: singleLoading } = useWholeGroup(() => props.pid, single, () => list.value?.state === "none" && (filter.value === "done" || isUnfolded(BY_STATE)));
const byState = computed(() =>
  groupThreads(filterTasks(singleThreads.value, filter.value)).map((g) => {
    if (g.id !== "done") return { ...g, count: g.items.length, hidden: 0 };
    const { rows, hidden } = foldDone(g.items, isUnfolded(BY_STATE) || filter.value === "done", totals.value.done);
    return { ...g, items: rows, count: totals.value.done, hidden };
  }),
);
/** The finished tasks fold, or can be folded again. */
const foldable = (g: { id: string; items: ThreadView[]; hidden: number }) => filter.value === "all" && g.id === "done" && (g.hidden > 0 || g.items.filter(isDone).length > DONE_SHOWN);

// The completed milestones of a narrow list. Folded they stay mounted: 全选 picks their tasks too, and the rows know them.
const DONE_MILESTONES = ":done";
const singleCol = useSingleColumn();
const narrow = computed(() => props.compact || singleCol.value);
const parts = computed(() => partitionMilestoneGroups(groups.value, narrow.value, filter.value));
const doneGroupsOpen = computed(() => isUnfolded(DONE_MILESTONES));
const foldedAway = (g: MilestoneGroup) => !doneGroupsOpen.value && parts.value.completed.includes(g);
const inOrder = computed(() => [...parts.value.primary, ...parts.value.completed]);
const sumOf = (count: "tasks_done" | "tasks_total") => parts.value.completed.reduce((n, g) => n + (g.milestone?.[count] ?? 0), 0);

const waitingOn = computed(() => new Map(props.waiting.flatMap((w) => (w.thread_no == null ? [] : [[w.thread_no, w] as const])).reverse()));

// What the user opened or closed; the others follow the milestone under way.
const keyOf = (g: MilestoneGroup) => g.milestone?.id ?? "";
const isExpanded = (g: MilestoneGroup) => left.value.expanded[keyOf(g)] ?? g.milestone?.status === "doing";
const setExpanded = (g: MilestoneGroup, on: boolean) => leave({ expanded: { [keyOf(g)]: on } });

const editorOpen = computed(() => list.value?.state === "draft" || (editing.value && ready.value));
const startEdit = () => (props.compact ? emit("edit") : void (editing.value = true));

// Picking, menus and actions on the tasks (useTaskList).
const root = ref<HTMLElement | null>(null);
const tasksOf = useFetchGroup(() => props.pid);
const reach = <T,>(tasks: Promise<T>) => tasks.catch((e: unknown) => (toast.error(errorText(e)), null));
const tasks = provideTaskList({
  pid: () => props.pid,
  threads: () => listed.value,
  waiting: () => waitingOn.value,
  visible: () => Boolean(list.value) && !splitting.value && !editorOpen.value,
  keeps: (t) => filterTasks([t], filter.value).length > 0,
  narrow,
  selectable: () => props.selectable,
  groups: () => (ready.value ? inOrder.value.filter((g) => !foldedAway(g)).map(keyOf) : [BY_STATE]),
  everything: async () => {
    const all = await reach(Promise.all((ready.value ? groups.value : [single.value]).map(tasksOf)));
    return filterTasks(all?.flat() ?? [], filter.value);
  },
  reveal: (found) => {
    if (found.some((t) => !filterTasks([t], filter.value).length)) filter.value = "all";
    if (parts.value.completed.some((g) => found.some((t) => t.milestone_id === g.milestone?.id))) setUnfolded(DONE_MILESTONES, true);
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
      <TaskFilters v-if="totals.all || list.archived" v-model="filter" :threads="live" :totals="totals" :archived="list.archived" :compact="compact" />
    </div>

    <div v-if="ready" class="divide-y overflow-hidden rounded-xl border bg-panel">
      <template v-for="g in inOrder" :key="keyOf(g)">
        <button
          v-if="g === parts.completed[0]"
          type="button"
          :aria-expanded="doneGroupsOpen"
          class="flex w-full items-center gap-2.5 px-3 py-2.5 text-left text-[13px] transition-colors hover:bg-raised/50 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring"
          data-done-milestones-fold
          @click="setUnfolded(DONE_MILESTONES, !doneGroupsOpen)"
        >
          <MilestoneMark status="done" />
          <span class="min-w-0 flex-1 font-medium">{{ $t("已完成 {n} 个里程碑", { n: parts.completed.length }) }}</span>
          <span v-if="sumOf('tasks_total')" class="shrink-0 text-xs text-muted-foreground">{{ sumOf("tasks_done") }}/{{ sumOf("tasks_total") }}</span>
          <ChevronDown :class="cn('size-4 shrink-0 text-muted-foreground transition-transform duration-150', !doneGroupsOpen && '-rotate-90')" :stroke-width="1.8" />
        </button>
        <MilestoneGroupRow v-show="!foldedAway(g)" :id="keyOf(g)" :pid="pid" :group="g" :filter="filter" :waiting="waitingOn" :compact="compact" :expanded="!foldedAway(g) && isExpanded(g)" @update:expanded="(on) => setExpanded(g, on)" :unfolded="isUnfolded(keyOf(g))" @update:unfolded="(on) => setUnfolded(keyOf(g), on)" @pick="(on) => pick(g, on)" @tidy="tidy(g)" @show-archived="filter = 'archived'" />
      </template>
    </div>
    <p v-else-if="!totals.all && filter === 'all'" :class="EMPTY">{{ $t("这里还没有任务。直接跟统筹说要做什么就行。") }}</p>
    <Loading v-else-if="!byState.length && (singleLoading || archived.isLoading.value)" />
    <p v-else-if="!byState.length" :class="EMPTY">{{ $t("没有符合当前筛选的任务。") }}</p>
    <div v-else class="divide-y overflow-hidden rounded-xl border bg-panel">
      <div v-for="g in byState" :key="g.id" class="flex flex-col">
        <h3 class="bg-raised/45 px-3.5 py-1.5 text-xs font-medium text-muted-foreground">{{ g.label }} · {{ g.count }}</h3>
        <div class="divide-y divide-border/60">
          <TaskRow v-for="t in g.items" :key="t.id" :thread="t" :waiting="waitingOn.get(t.no)" :compact="compact" />
          <DoneFold v-if="foldable(g)" :model-value="isUnfolded(BY_STATE)" :hidden="g.hidden" @update:model-value="(on) => setUnfolded(BY_STATE, on)" />
        </div>
      </div>
    </div>
    <TaskOverlays />
  </section>
</template>
