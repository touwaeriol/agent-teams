<script setup lang="ts">
import type { TaskState } from "./task";
import { TONE_PILL } from "./task";

defineProps<{ state: TaskState }>();
</script>

<template>
  <span :class="['inline-flex h-6 shrink-0 items-center gap-1.5 whitespace-nowrap rounded-full px-2.5 text-xs font-medium', TONE_PILL[state.tone]]" data-task-pill>
    <span :class="['size-1.5 rounded-full bg-current', state.spin && 'animate-pulse']" aria-hidden="true" />{{ state.label }}
  </span>
</template>
