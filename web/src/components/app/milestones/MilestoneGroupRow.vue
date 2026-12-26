<script setup lang="ts">
// One milestone (or the tasks without one) that opens into its tasks. The home lists open tasks and the latest ended
// ones only: an open milestone with more than that asks for its own.
import { $t } from "@/i18n";
import { ChevronDown } from "lucide-vue-next";
import { computed } from "vue";
import { milestones as milestoneActions } from "@/api/actions";
import { useAction } from "@/api/mutations";
import { keys, useMilestoneThreads } from "@/api/queries";
import type { WaitingItem } from "@/api/views";
import { markdownText } from "@/lib/markdown";
import { cn, shortDate } from "@/lib/utils";
import { filterTasks, groupCount, liveThreads, MILESTONE_LABEL, taskTone, type MilestoneGroup, type MilestoneStatus, type TaskFilter } from "./milestones";
import MilestoneMark from "./MilestoneMark.vue";
import TaskRow from "./TaskRow.vue";

const props = defineProps<{ pid: string; group: MilestoneGroup; filter: TaskFilter; waiting: Map<number, WaitingItem>; compact?: boolean }>();
defineEmits<{ open: [no: number] }>();
const expanded = defineModel<boolean>("expanded", { required: true });

const milestone = computed(() => props.group.milestone);
const older = computed(() => (milestone.value?.tasks_total ?? 0) > props.group.threads.length);
const all = useMilestoneThreads(() => props.pid, () => milestone.value?.id ?? "", () => (expanded.value || props.filter !== "all") && older.value);
const threads = computed(() => (older.value && all.data.value ? liveThreads(all.data.value) : props.group.threads));
const shown = computed(() => filterTasks(threads.value, props.filter));
const open = computed(() => (props.filter === "all" ? expanded.value : shown.value.length > 0));

const LABEL_TONE: Record<MilestoneStatus, string> = { done: "text-ok", doing: "text-info", todo: "text-muted-foreground" };
/** The status the user can give it: a milestone is never done by itself. */
const next = computed<MilestoneStatus>(() => (milestone.value?.status === "done" ? "doing" : "done"));
const setStatus = useAction((v: { mid: string; status: MilestoneStatus }) => milestoneActions.setStatus(props.pid, v.mid, v.status), {
  invalidate: () => [keys.milestones(props.pid), keys.projects],
});
</script>

<template>
  <div class="flex flex-col" :data-milestone-id="milestone?.id ?? 'none'">
    <button
      type="button"
      :aria-expanded="open"
      class="flex w-full items-start gap-2.5 px-3.5 py-3 text-left transition-colors hover:bg-raised/50 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring"
      @click="expanded = !expanded"
    >
      <MilestoneMark :status="milestone?.status ?? null" class="mt-0.5" />
      <span class="flex min-w-0 flex-1 flex-col gap-1">
        <span class="flex flex-wrap items-center gap-x-3">
          <span class="at-wrap text-[14px] font-semibold leading-5">{{ milestone?.title ?? $t("没归到里程碑的任务") }}</span>
          <span v-if="milestone" :class="cn('text-[11px] font-medium', LABEL_TONE[milestone.status])">{{ MILESTONE_LABEL[milestone.status] }}</span>
        </span>
        <span v-if="milestone?.done_when" class="at-wrap whitespace-pre-line text-xs leading-[18px] text-muted-foreground">{{ markdownText(milestone.done_when) }}</span>
        <span v-if="milestone?.status === 'doing' && threads.length" class="mt-0.5 flex max-w-[180px] items-center gap-1" aria-hidden="true">
          <span v-for="t in threads" :key="t.id" :class="cn('h-[3.5px] flex-1 rounded-full', taskTone(t).bar)" />
        </span>
      </span>
      <span class="mt-0.5 flex shrink-0 items-center gap-1.5 whitespace-nowrap text-xs text-muted-foreground">
        <span><span v-if="milestone?.done_at && !compact" class="single:hidden">{{ shortDate(milestone.done_at) }} · </span>{{ groupCount(group) }}</span>
        <ChevronDown :class="cn('size-4 shrink-0 transition-transform duration-150', !open && '-rotate-90')" :stroke-width="1.8" />
      </span>
    </button>
    <div v-if="open" class="divide-y divide-border/50 border-t border-border/70 bg-background/45">
      <p v-if="all.isLoading.value" class="px-4 py-2 text-xs text-muted-foreground">{{ $t("正在取更早的任务…") }}</p>
      <p v-else-if="!shown.length" class="px-4 py-3 text-xs text-muted-foreground">{{ $t("这个里程碑还没有拆出任务。") }}</p>
      <TaskRow v-for="t in shown" :key="t.id" :thread="t" :waiting="waiting.get(t.no)" :compact="compact" @open="(no) => $emit('open', no)" />
      <div v-if="milestone && filter === 'all'" class="flex justify-end px-3 py-1.5">
        <el-button size="small" text :loading="setStatus.isPending.value" data-milestone-status @click="setStatus.mutate({ mid: milestone.id, status: next })">
          {{ next === "done" ? $t("标为完成") : $t("改回进行中") }}
        </el-button>
      </div>
    </div>
  </div>
</template>
