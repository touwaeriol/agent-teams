<script setup lang="ts">
/** A folded set of task rows (#93: an independent group, or a meeting's attendees): one header line, click to unfold. */
import { ChevronDown, ChevronRight } from "lucide-vue-next";
import { ref } from "vue";
import type { TaskView, ThreadView } from "@/api/views";
import TaskRow from "./TaskRow.vue";

defineProps<{ thread: ThreadView; tasks: TaskView[]; all: TaskView[] }>();
const open = ref(false);
</script>

<template>
  <div class="flex flex-col">
    <button type="button" :aria-expanded="open" class="flex min-h-[26px] items-center gap-1.5 text-left text-[13px] hover:text-foreground" @click="open = !open">
      <ChevronDown v-if="open" aria-hidden="true" class="size-3.5 shrink-0 text-muted-foreground" />
      <ChevronRight v-else aria-hidden="true" class="size-3.5 shrink-0 text-muted-foreground" />
      <slot />
    </button>
    <div v-if="open && tasks.length > 0" class="ml-[7px] flex flex-col border-l border-dashed pl-[13px]">
      <TaskRow v-for="t in tasks" :key="t.id" :thread="thread" :task="t" :all="all" />
    </div>
  </div>
</template>
