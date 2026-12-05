<script setup lang="ts">
/** A main task's small tasks (cancelled ones left out). */
import { computed } from "vue";
import type { TaskView, ThreadView } from "@/api/views";
import TaskRow from "./TaskRow.vue";

const props = defineProps<{ thread: ThreadView; tasks: TaskView[]; all: TaskView[] }>();
const rows = computed(() => props.tasks.filter((t) => t.status !== "cancelled"));
</script>

<template>
  <div v-if="rows.length > 0" class="ml-[7px] flex flex-col border-l pl-[17px]">
    <TaskRow v-for="t in rows" :key="t.id" :thread="thread" :task="t" :all="all" />
  </div>
</template>
