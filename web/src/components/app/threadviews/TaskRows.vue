<script setup lang="ts">
import { $t } from "@/i18n";
/** A main task's small tasks; #93: a group's copies fold into one line, a meeting's attendee tasks under the meeting. */
import { computed } from "vue";
import { useMeetings } from "@/api/queries";
import type { TaskView, ThreadView } from "@/api/views";
import { groupPanelState, meetingLook, panelNote } from "@/lib/meetings";
import { groupStats, groupTimes, taskItems, type TaskItem } from "@/lib/taskGroups";
import StateMark from "../StateMark.vue";
import TaskFold from "./TaskFold.vue";
import TaskRow from "./TaskRow.vue";

const props = defineProps<{ thread: ThreadView; tasks: TaskView[]; all: TaskView[] }>();
const meetings = useMeetings(() => props.thread.id);
const live = (ts: TaskView[]) => ts.filter((t) => t.status !== "cancelled");

/** A row ready to draw: its key, and a fold's header line and live tasks. */
type Row = { key: string; item: TaskItem; title?: string; note?: string; badge?: string; tasks?: TaskView[]; look?: ReturnType<typeof meetingLook> };

function groupRow(item: TaskItem & { kind: "group" }): Row {
  const s = groupStats(item.tasks);
  const review = item.tasks[0]?.kind === "review";
  const what = review ? $t("独立审核组 {group}", { group: item.group }) : $t("独立执行组 {group}", { group: item.group });
  const times = groupTimes(item.group, props.all);
  const note = panelNote(groupPanelState(item.tasks, meetings.data.value ?? []));
  return {
    key: `g:${item.group}`,
    item,
    tasks: live(item.tasks),
    title: $t("{what} · {n} 份 · {done} 已交", { what, n: s.copies, done: s.delivered }),
    note: note || undefined,
    badge: !note && times > 1 ? $t("约 {n}×", { n: times }) : undefined,
  };
}

function meetingRow(item: TaskItem & { kind: "meeting" }): Row {
  const m = meetings.data.value?.find((x) => x.id === item.meeting);
  const look = meetingLook(m?.state ?? "");
  return { key: `m:${item.meeting}`, item, tasks: live(item.tasks), look, title: [$t("会议 {id}", { id: item.meeting }), m?.topic].filter(Boolean).join(" · "), note: m ? look.label : undefined };
}

const rows = computed<Row[]>(() =>
  taskItems(props.tasks).flatMap((item): Row[] => {
    if (item.kind === "task") return item.task.status === "cancelled" ? [] : [{ key: item.task.id, item }];
    if (item.kind === "group") return [groupRow(item)];
    return live(item.tasks).length ? [meetingRow(item)] : [];
  }),
);
</script>

<template>
  <div v-if="rows.length > 0" class="ml-[7px] flex flex-col border-l pl-[17px]">
    <template v-for="r in rows" :key="r.key">
      <TaskRow v-if="r.item.kind === 'task'" :thread="thread" :task="r.item.task" :all="all" />
      <TaskFold v-else :thread="thread" :tasks="r.tasks ?? []" :all="all" :data-task-fold="r.item.kind">
        <StateMark v-if="r.look" :look="r.look" :size="6" />
        <span class="min-w-0 flex-1 truncate">{{ r.title }}</span>
        <span v-if="r.note" class="text-[11px]" :style="{ color: r.look?.tone }" :class="!r.look && 'text-muted-foreground'">{{ r.note }}</span>
        <span v-if="r.badge" class="rounded bg-foreground/[0.06] px-1 text-[11px] text-muted-foreground" :title="$t('大约是单人做的倍数')">{{ r.badge }}</span>
      </TaskFold>
    </template>
  </div>
</template>
