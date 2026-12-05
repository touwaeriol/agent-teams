<script setup lang="ts">
import { $t } from "@/i18n";
/** A main task's small tasks; #93: a group's copies fold into one line. */
import { computed } from "vue";
import type { TaskView, ThreadView } from "@/api/views";
import { groupStats, groupTimes, taskItems, type TaskItem } from "@/lib/taskGroups";
import TaskFold from "./TaskFold.vue";
import TaskRow from "./TaskRow.vue";

const props = defineProps<{ thread: ThreadView; tasks: TaskView[]; all: TaskView[] }>();
const live = (ts: TaskView[]) => ts.filter((t) => t.status !== "cancelled");

/** A row ready to draw: its key, and a fold's header line and live tasks. */
type Row = { key: string; item: TaskItem; title?: string; badge?: string; tasks?: TaskView[] };

function groupRow(item: TaskItem & { kind: "group" }): Row {
  const s = groupStats(item.tasks);
  const review = item.tasks[0]?.kind === "review";
  const what = review ? $t("独立审核组 {group}", { group: item.group }) : $t("独立执行组 {group}", { group: item.group });
  const times = groupTimes(item.group, props.all);
  return {
    key: `g:${item.group}`,
    item,
    tasks: live(item.tasks),
    title: $t("{what} · {n} 份 · {done} 已交", { what, n: s.copies, done: s.delivered }),
    badge: times > 1 ? $t("约 {n}×", { n: times }) : undefined,
  };
}

const rows = computed<Row[]>(() =>
  taskItems(props.tasks).flatMap((item): Row[] => {
    if (item.kind === "group") return [groupRow(item)];
    return item.task.status === "cancelled" ? [] : [{ key: item.task.id, item }];
  }),
);
</script>

<template>
  <div v-if="rows.length > 0" class="ml-[7px] flex flex-col border-l pl-[17px]">
    <template v-for="r in rows" :key="r.key">
      <TaskRow v-if="r.item.kind === 'task'" :thread="thread" :task="r.item.task" :all="all" />
      <TaskFold v-else :thread="thread" :tasks="r.tasks ?? []" :all="all" :data-task-fold="r.item.kind">
        <span class="min-w-0 flex-1 truncate">{{ r.title }}</span>
        <span v-if="r.badge" class="rounded bg-foreground/[0.06] px-1 text-[11px] text-muted-foreground" :title="$t('大约是单人做的倍数')">{{ r.badge }}</span>
      </TaskFold>
    </template>
  </div>
</template>
