<script setup lang="ts">
/** 统筹聊天右上角悬浮的小胶囊：里程碑 1/3，点开进展。还没有里程碑时显示任务数。 */
import { Flag } from "lucide-vue-next";
import { computed } from "vue";
import type { ThreadView } from "@/api/views";
import { planOf } from "../plan";

const props = defineProps<{ pid: string; threads: ThreadView[] }>();
const emit = defineEmits<{ open: [] }>();
const plan = computed(() => planOf(props.pid));
const text = computed(() => {
  if (plan.value.state === "draft") return "里程碑等你确认";
  if (plan.value.state === "ready") return `里程碑 ${plan.value.milestones.filter((m) => m.status === "done").length}/${plan.value.milestones.length}`;
  return `任务 ${props.threads.filter((t) => !["done", "failed", "archived"].includes(t.status)).length}`;
});
</script>

<template>
  <button
    type="button"
    class="absolute right-3 top-3 z-[4] flex h-9 items-center gap-1.5 rounded-full border bg-panel px-3.5 text-[13px] font-medium shadow-[0_4px_14px_rgba(31,30,28,0.12)] hover:bg-raised md:right-[52px]"
    data-milestone-fab
    @click="emit('open')"
  >
    <Flag class="size-3.5 text-muted-foreground" :stroke-width="1.9" aria-hidden="true" /><span class="tabular-nums">{{ text }}</span>
  </button>
</template>
