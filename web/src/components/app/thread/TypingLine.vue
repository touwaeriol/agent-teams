<script setup lang="ts">
/** One quiet line at the bottom while the thread is going. */
import { computed } from "vue";
import type { ThreadView } from "@/api/views";
import ProgressLine from "../ProgressLine.vue";
import { sessionText } from "../session/session";
import { typingLine } from "./detail";

const props = defineProps<{ thread: ThreadView; session?: boolean }>();
const line = computed(() => {
  const l = typingLine(props.thread);
  return l && props.session ? { ...l, text: sessionText(l.text) } : l;
});
</script>

<template>
  <ProgressLine :line="line" />
</template>
