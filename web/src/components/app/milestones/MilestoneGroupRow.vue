<script setup lang="ts">
// One milestone (or the tasks without one) that opens into its tasks. The home lists open tasks and the latest ended
// ones only: an open milestone with more than that asks for its own. Its finished tasks fold to the latest few
// (taskSelect.foldDone). On hover its mark is a checkbox for all its tasks, and a ⋯ shows (归档已完成的 N 个).
import { $t } from "@/i18n";
import { Archive, ChevronDown, CircleCheck, ListChecks, MoreHorizontal, RotateCcw } from "lucide-vue-next";
import { computed, onBeforeUnmount, ref, watch } from "vue";
import { milestones as milestoneActions } from "@/api/actions";
import { useAction } from "@/api/mutations";
import { keys, useMilestoneThreads } from "@/api/queries";
import type { WaitingItem } from "@/api/views";
import IconMenu from "@/components/common/IconMenu.vue";
import { markdownText } from "@/lib/markdown";
import { cn, shortDate } from "@/lib/utils";
import { doneToArchive, filterTasks, groupCount, isDone, liveThreads, MILESTONE_LABEL, taskTone, type MilestoneGroup, type MilestoneStatus, type TaskFilter } from "./milestones";
import MilestoneMark from "./MilestoneMark.vue";
import SelectMark from "./SelectMark.vue";
import TaskRow from "./TaskRow.vue";
import { checkOf, DONE_SHOWN, foldDone } from "./taskSelect";
import { useTaskList } from "./useTaskList";

const props = defineProps<{ pid: string; id: string; group: MilestoneGroup; filter: TaskFilter; waiting: Map<number, WaitingItem>; compact?: boolean }>();
/** `pick`: all its tasks that the filter keeps (the list fetches the ones left out); `tidy`: archive its finished ones. */
const emit = defineEmits<{ pick: [on: boolean]; tidy: []; showArchived: [] }>();
const expanded = defineModel<boolean>("expanded", { required: true });

const list = useTaskList();
const milestone = computed(() => props.group.milestone);
const archived = computed(() => props.filter === "archived");
const older = computed(() => !archived.value && (milestone.value?.tasks_total ?? 0) - (milestone.value?.tasks_archived ?? 0) > props.group.threads.length);
const all = useMilestoneThreads(() => props.pid, () => milestone.value?.id ?? "", () => (expanded.value || props.filter !== "all") && older.value);
const threads = computed(() => (older.value && all.data.value ? liveThreads(all.data.value) : props.group.threads));
const shown = computed(() => filterTasks(threads.value, props.filter));
const open = computed(() => (props.filter === "all" ? expanded.value : shown.value.length > 0));
const unfolded = ref(false);
const folded = computed(() => (props.filter === "all" ? foldDone(shown.value, unfolded.value) : { rows: shown.value, hidden: 0 }));
watch([threads, folded, open], () => list.show(props.id, { all: threads.value, rows: open.value ? folded.value.rows : [] }), { immediate: true });
onBeforeUnmount(() => list.show(props.id, null));

/** The tasks the milestone's checkbox stands for; not known yet to be all while older ones were left out. */
const check = computed(() => {
  const state = checkOf(shown.value.map((t) => t.no), new Set(list.picked.value.map((t) => t.no)));
  return state === "all" && older.value && !all.data.value ? "some" : state;
});
const toArchive = computed(() => doneToArchive({ milestone: milestone.value, threads: threads.value }));

const LABEL_TONE: Record<MilestoneStatus, string> = { done: "text-ok", doing: "text-info", todo: "text-muted-foreground" };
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
        class="flex w-full items-start gap-2.5 px-3.5 py-3 text-left transition-colors hover:bg-raised/50 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring"
        @click="expanded = !expanded"
      >
        <MilestoneMark :status="milestone?.status ?? null" :class="cn('mt-0.5', list.selectable() && shown.length && 'group-hover/milestone:invisible touch:group-hover/milestone:visible', check !== 'none' && '!invisible')" />
        <span class="flex min-w-0 flex-1 flex-col gap-1">
          <span class="flex flex-wrap items-center gap-x-3">
            <span class="at-wrap text-[14px] font-semibold leading-5">{{ milestone?.title ?? $t("没归到里程碑的任务") }}</span>
            <span v-if="milestone" :class="cn('text-[11px] font-medium', LABEL_TONE[milestone.status])">{{ MILESTONE_LABEL[milestone.status] }}</span>
          </span>
          <span v-if="milestone?.done_when" class="at-wrap whitespace-pre-line text-xs leading-[18px] text-muted-foreground">{{ markdownText(milestone.done_when) }}</span>
          <span v-if="milestone?.status === 'doing' && threads.length && !archived" class="mt-0.5 flex max-w-[180px] items-center gap-1" aria-hidden="true">
            <span v-for="n in milestone.tasks_archived ?? 0" :key="n" class="h-[3.5px] flex-1 rounded-full bg-ok" />
            <span v-for="t in threads" :key="t.id" :class="cn('h-[3.5px] flex-1 rounded-full', taskTone(t).bar)" />
          </span>
        </span>
        <span class="mt-0.5 flex shrink-0 items-center gap-1.5 whitespace-nowrap text-xs text-muted-foreground">
          <span :class="cn('group-hover/milestone:invisible group-focus-within/milestone:invisible touch:!visible touch:mr-8')"><span v-if="milestone?.done_at && !compact" class="single:hidden">{{ shortDate(milestone.done_at) }} · </span>{{ groupCount(group) }}</span>
          <ChevronDown :class="cn('size-4 shrink-0 transition-transform duration-150', !open && '-rotate-90')" :stroke-width="1.8" />
        </span>
      </button>
      <SelectMark
        v-if="list.selectable() && shown.length"
        :state="check"
        :label="$t('选择「{title}」的全部任务', { title: milestone?.title ?? $t('没归到里程碑的任务') })"
        :class="['absolute left-1.5 top-1.5 opacity-0 focus-visible:opacity-100', check !== 'none' || list.picking.value ? 'opacity-100' : 'touch:hidden group-hover/milestone:opacity-100']"
        @click="emit('pick', check !== 'all')"
      />
      <IconMenu
        :label="$t('里程碑的操作')"
        class="absolute right-9 top-1.5 opacity-0 focus-within:opacity-100 group-hover/milestone:opacity-100 has-[[aria-expanded=true]]:opacity-100 touch:opacity-100"
        popper-class="w-60"
        @command="run"
      >
        <MoreHorizontal :stroke-width="1.8" />
        <template #menu>
          <el-dropdown-item v-if="list.selectable()" command="pick" :disabled="!shown.length"><ListChecks /> {{ filter === "all" ? $t("选择全部任务") : $t("选择筛选出的任务") }}</el-dropdown-item>
          <el-dropdown-item command="tidy" :disabled="!toArchive"><Archive /> {{ $t("归档已完成的 {n} 个", { n: toArchive }) }}</el-dropdown-item>
          <el-dropdown-item v-if="milestone" command="status" divided><component :is="next === 'done' ? CircleCheck : RotateCcw" /> {{ next === "done" ? $t("标为完成") : $t("改回进行中") }}</el-dropdown-item>
        </template>
      </IconMenu>
    </div>
    <div v-if="open" class="divide-y divide-border/50 border-t border-border/70 bg-background/45">
      <p v-if="all.isLoading.value" class="px-4 py-2 text-xs text-muted-foreground">{{ $t("正在取更早的任务…") }}</p>
      <p v-else-if="!shown.length && milestone?.tasks_archived" class="px-4 py-3 text-xs text-muted-foreground">
        {{ $t("{n} 个任务都已完成并归档。", { n: milestone.tasks_archived }) }}<button type="button" class="font-medium text-info hover:underline" @click="emit('showArchived')">{{ $t("查看已归档") }}</button>
      </p>
      <p v-else-if="!shown.length" class="px-4 py-3 text-xs text-muted-foreground">{{ $t("这个里程碑还没有拆出任务。") }}</p>
      <TaskRow v-for="t in folded.rows" :key="t.id" :thread="t" :waiting="waiting.get(t.no)" :compact="compact" />
      <button
        v-if="folded.hidden || (unfolded && filter === 'all' && shown.filter(isDone).length > DONE_SHOWN)"
        type="button"
        :aria-expanded="unfolded"
        class="flex w-full items-center gap-2 py-2 pl-[15px] pr-3.5 text-left text-xs text-muted-foreground transition-colors hover:bg-raised/60 hover:text-foreground"
        data-done-fold
        @click="unfolded = !unfolded"
      >
        <ChevronDown :class="cn('size-3.5 transition-transform duration-150', unfolded && 'rotate-180')" :stroke-width="1.8" />{{ unfolded ? $t("只看最近完成的") : $t("还有 {n} 个已完成", { n: folded.hidden }) }}
      </button>
      <div v-if="milestone && filter === 'all'" class="flex justify-end px-3 py-1.5">
        <el-button size="small" text :loading="setStatus.isPending.value" data-milestone-status @click="setStatus.mutate({ mid: milestone.id, status: next })">
          {{ next === "done" ? $t("标为完成") : $t("改回进行中") }}
        </el-button>
      </div>
    </div>
  </div>
</template>
