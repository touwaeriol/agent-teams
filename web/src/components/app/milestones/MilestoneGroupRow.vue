<script setup lang="ts">
// One milestone (or the tasks without one) that opens into its tasks. The home lists open tasks and the latest ended
// ones only: an open milestone with more than that asks for its own. Its finished tasks fold to the latest few
// (taskSelect.foldDone). On hover its mark is a checkbox for all its tasks, and a ⋯ shows (归档已完成的 N 个).
// Narrow (the panel, phones): the title has the row to itself, state and count share the line under it, and the summary
// is cut short; a click on it opens it in full while the milestone is open.
import { $t } from "@/i18n";
import { Archive, ChevronDown, CircleCheck, ListChecks, MoreHorizontal, RotateCcw } from "lucide-vue-next";
import { computed, onBeforeUnmount, ref, watch } from "vue";
import { milestones as milestoneActions } from "@/api/actions";
import { useAction } from "@/api/mutations";
import { keys } from "@/api/queries";
import type { WaitingItem } from "@/api/views";
import IconMenu from "@/components/common/IconMenu.vue";
import { markdownText } from "@/lib/markdown";
import { cn, shortDate } from "@/lib/utils";
import { barSegments, doneToArchive, filterTasks, groupCount, isDone, MILESTONE_LABEL, shortGroupCount, taskTone, type MilestoneGroup, type MilestoneStatus, type TaskFilter } from "./milestones";
import DoneFold from "./DoneFold.vue";
import MilestoneMark from "./MilestoneMark.vue";
import SelectMark from "./SelectMark.vue";
import TaskRow from "./TaskRow.vue";
import { checkOf, DONE_SHOWN, foldDone } from "./taskSelect";
import { useTaskList } from "./useTaskList";
import { useWholeGroup } from "./useWholeGroup";

const props = defineProps<{ pid: string; id: string; group: MilestoneGroup; filter: TaskFilter; waiting: Map<number, WaitingItem>; compact?: boolean }>();
/** `pick`: all its tasks that the filter keeps (the list fetches the ones left out); `tidy`: archive its finished ones. */
const emit = defineEmits<{ pick: [on: boolean]; tidy: []; showArchived: [] }>();
const expanded = defineModel<boolean>("expanded", { required: true });
/** All its finished tasks show, not only the latest few. */
const unfolded = defineModel<boolean>("unfolded", { default: false });

const list = useTaskList();
const narrow = computed(() => props.compact || list.single.value);
const milestone = computed(() => props.group.milestone);
const archived = computed(() => props.filter === "archived");
/** Only finished tasks are ever left out by the page. */
const { threads, whole, loading } = useWholeGroup(() => props.pid, () => props.group, () => (props.filter === "all" ? expanded.value : props.filter === "done"));
const shown = computed(() => filterTasks(threads.value, props.filter));
const open = computed(() => (props.filter === "all" ? expanded.value : shown.value.length > 0 || loading.value));
const folded = computed(() => (props.filter === "all" ? foldDone(shown.value, unfolded.value, props.group.total) : { rows: shown.value, hidden: 0 }));
const foldable = computed(() => props.filter === "all" && (folded.value.hidden > 0 || shown.value.filter(isDone).length > DONE_SHOWN));
watch([threads, folded, open], () => list.show(props.id, { all: threads.value, rows: open.value ? folded.value.rows : [] }), { immediate: true });
onBeforeUnmount(() => list.show(props.id, null));

/** The tasks the milestone's checkbox stands for; never "all" while some are not loaded. */
const check = computed(() => {
  const state = checkOf(shown.value.map((t) => t.no), new Set(list.picked.value.map((t) => t.no)));
  return state === "all" && !whole.value ? "some" : state;
});
const loaded = computed(() => ({ ...props.group, threads: threads.value }));
const toArchive = computed(() => (archived.value ? 0 : doneToArchive(loaded.value)));

const LABEL_TONE: Record<MilestoneStatus, string> = { done: "text-ok", doing: "text-info", todo: "text-muted-foreground" };
const summary = computed(() => (milestone.value?.done_when ? markdownText(milestone.value.done_when) : ""));
const summaryOpen = ref(false);
watch(open, (on) => !on && (summaryOpen.value = false));
/** Closed, the summary is part of the row: the click opens the milestone. */
function clickSummary(e: MouseEvent) {
  if (!open.value) return;
  e.stopPropagation();
  summaryOpen.value = !summaryOpen.value;
}
const bar = computed(() => (milestone.value?.status === "doing" && !archived.value && threads.value.length ? barSegments(threads.value, milestone.value.tasks_archived) : []));
/** The status the user can give it: a milestone is never done by itself. */
const next = computed<MilestoneStatus>(() => (milestone.value?.status === "done" ? "doing" : "done"));
const setStatus = useAction((v: { mid: string; status: MilestoneStatus }) => milestoneActions.setStatus(props.pid, v.mid, v.status), {
  invalidate: () => [keys.milestones(props.pid), keys.projects],
});
function run(command: string) {
  if (command === "pick") return emit("pick", true);
  if (command === "tidy") return emit("tidy");
  if (milestone.value) setStatus.mutate({ mid: milestone.value.id, status: next.value });
}
</script>

<template>
  <div class="flex flex-col" :data-milestone-id="milestone?.id ?? 'none'">
    <div class="group/milestone relative">
      <button
        type="button"
        :aria-expanded="open"
        :class="cn('flex w-full items-start gap-2.5 text-left transition-colors hover:bg-raised/50 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring', narrow ? 'px-3 py-2.5' : 'px-3.5 py-3')"
        @click="expanded = !expanded"
      >
        <MilestoneMark :status="milestone?.status ?? null" :class="cn('mt-0.5', list.selectable() && shown.length && 'group-hover/milestone:invisible touch:group-hover/milestone:visible', check !== 'none' && '!invisible')" />
        <span v-if="narrow" class="flex min-w-0 flex-1 flex-col gap-0.5">
          <span class="at-wrap line-clamp-2 text-[14px] font-semibold leading-5">{{ milestone?.title ?? $t("没归到里程碑的任务") }}</span>
          <span class="flex items-center gap-1.5 text-xs leading-4 text-muted-foreground">
            <template v-if="milestone"><span :class="cn('shrink-0 font-medium', LABEL_TONE[milestone.status])">{{ MILESTONE_LABEL[milestone.status] }}</span><span>·</span></template>
            <span class="shrink-0">{{ shortGroupCount(loaded) }}</span>
            <span v-if="bar.length" class="ml-1 flex max-w-[88px] flex-1 items-center gap-0.5" aria-hidden="true">
              <span v-for="s in bar" :key="s.bar" :class="cn('h-[3.5px] basis-0 rounded-full', s.bar)" :style="{ flexGrow: s.n }" />
            </span>
          </span>
          <span
            v-if="summary && (open || milestone?.status !== 'done')"
            :class="cn('at-wrap text-xs leading-[18px] text-muted-foreground', summaryOpen ? 'whitespace-pre-line' : open ? 'line-clamp-2' : 'line-clamp-1')"
            data-milestone-summary
            @click="clickSummary"
          >{{ summary }}</span>
        </span>
        <span v-else class="flex min-w-0 flex-1 flex-col gap-1">
          <span class="flex flex-wrap items-center gap-x-3">
            <span class="at-wrap text-[14px] font-semibold leading-5">{{ milestone?.title ?? $t("没归到里程碑的任务") }}</span>
            <span v-if="milestone" :class="cn('text-[11px] font-medium', LABEL_TONE[milestone.status])">{{ MILESTONE_LABEL[milestone.status] }}</span>
          </span>
          <span v-if="summary" class="at-wrap whitespace-pre-line text-xs leading-[18px] text-muted-foreground">{{ summary }}</span>
          <span v-if="milestone?.status === 'doing' && threads.length && !archived" class="mt-0.5 flex max-w-[180px] items-center gap-1" aria-hidden="true">
            <span v-for="n in milestone.tasks_archived ?? 0" :key="n" class="h-[3.5px] flex-1 rounded-full bg-ok" />
            <span v-for="t in threads" :key="t.id" :class="cn('h-[3.5px] flex-1 rounded-full', taskTone(t).bar)" />
          </span>
        </span>
        <span :class="cn('mt-0.5 flex shrink-0 items-center gap-1.5 whitespace-nowrap text-xs text-muted-foreground', narrow && 'ml-5')">
          <span v-if="!narrow" :class="cn('group-hover/milestone:invisible group-has-[[aria-haspopup]:focus-visible]/milestone:invisible group-has-[[aria-haspopup][aria-expanded=true]]/milestone:invisible touch:!visible touch:mr-8')"><span v-if="milestone?.done_at">{{ shortDate(milestone.done_at) }} · </span>{{ groupCount(loaded) }}</span>
          <ChevronDown :class="cn('size-4 shrink-0 transition-transform duration-150', !open && '-rotate-90')" :stroke-width="1.8" />
        </span>
      </button>
      <SelectMark
        v-if="list.selectable() && shown.length"
        :state="check"
        :label="$t('选择「{title}」的全部任务', { title: milestone?.title ?? $t('没归到里程碑的任务') })"
        :class="['absolute opacity-0 focus-visible:opacity-100', narrow ? 'left-1 top-1' : 'left-1.5 top-1.5', check !== 'none' || list.picking.value ? 'opacity-100' : 'touch:hidden group-hover/milestone:opacity-100']"
        @click="emit('pick', check !== 'all')"
      />
      <IconMenu
        :label="$t('里程碑的操作')"
        :class="cn('absolute opacity-0 has-[:focus-visible]:opacity-100 group-hover/milestone:opacity-100 has-[[aria-expanded=true]]:opacity-100 touch:opacity-100', narrow ? 'right-7 top-1' : 'right-9 top-1.5')"
        popper-class="w-60"
        @command="run"
      >
        <MoreHorizontal :stroke-width="1.8" />
        <template #menu>
          <el-dropdown-item v-if="list.selectable()" command="pick" :disabled="!shown.length"><ListChecks /> {{ filter === "all" ? $t("选择全部任务") : $t("选择筛选出的任务") }}</el-dropdown-item>
          <el-dropdown-item command="tidy" :disabled="toArchive === 0"><Archive /> {{ toArchive === null ? $t("归档已完成的任务") : $t("归档已完成的 {n} 个", { n: toArchive }) }}</el-dropdown-item>
          <el-dropdown-item v-if="milestone" command="status" divided><component :is="next === 'done' ? CircleCheck : RotateCcw" /> {{ next === "done" ? $t("标为完成") : $t("改回进行中") }}</el-dropdown-item>
        </template>
      </IconMenu>
    </div>
    <!-- Indented to the milestone's title, less where the list is narrow. -->
    <div v-if="open" data-milestone-tasks :class="cn('divide-y divide-border/50 border-t border-border/70 bg-background/45', compact ? 'pl-4' : 'pl-[26px] single:pl-4')">
      <p v-if="loading" class="px-3.5 py-2 text-xs text-muted-foreground">{{ $t("正在取更早的任务…") }}</p>
      <p v-else-if="!shown.length && milestone?.tasks_archived" class="px-3.5 py-3 text-xs text-muted-foreground">
        {{ $t("{n} 个任务都已完成并归档。", { n: milestone.tasks_archived }) }}<button type="button" class="font-medium text-info hover:underline" @click="emit('showArchived')">{{ $t("查看已归档") }}</button>
      </p>
      <p v-else-if="!shown.length" class="px-3.5 py-3 text-xs text-muted-foreground">{{ $t("这个里程碑还没有拆出任务。") }}</p>
      <TaskRow v-for="t in folded.rows" :key="t.id" :thread="t" :waiting="waiting.get(t.no)" :compact="compact" />
      <DoneFold v-if="foldable" v-model="unfolded" :hidden="folded.hidden" />
      <div v-if="milestone && filter === 'all'" class="flex justify-end px-3 py-1.5">
        <el-button size="small" text :loading="setStatus.isPending.value" data-milestone-status @click="setStatus.mutate({ mid: milestone.id, status: next })">
          {{ next === "done" ? $t("标为完成") : $t("改回进行中") }}
        </el-button>
      </div>
    </div>
  </div>
</template>
