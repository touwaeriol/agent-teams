<script setup lang="ts">
/** One quiet progress line at the end of a chat: a spinner (or a still dot) and what is going on. */
import type { ProgressLine } from "@/lib/chatProgress";
import Dot from "./Dot.vue";
import Spin from "./Spin.vue";

defineProps<{ line: ProgressLine | null }>();
</script>

<template>
  <p v-if="line" role="status" class="flex items-center gap-2 text-xs text-muted-foreground">
    <Spin v-if="line.spin" color="#8A877F" :size="11" />
    <Dot v-else color="#B7B3AA" :size="6" class="mx-0.5" />
    {{ line.text }}
  </p>
</template>
