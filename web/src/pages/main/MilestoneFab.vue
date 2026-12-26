<script setup lang="ts">
/** Floating capsule at the top-right of CoordinatorChat when the right panel is folded: shows milestone progress (or active task count) and opens the panel. */
import { Flag } from "lucide-vue-next";
import { computed } from "vue";
import { useMilestones, useProject } from "@/api/queries";
import type { ThreadView } from "@/api/views";
import { $t } from "@/i18n";
import { milestoneSummary } from "./panelView";

const props = defineProps<{ pid: string; threads: ThreadView[] }>();
const emit = defineEmits<{ open: [] }>();
const project = useProject(() => props.pid);
const milestones = useMilestones(() => props.pid);
const summary = computed(() => milestoneSummary(project.data.value, milestones.data.value));
const activeCount = computed(() => props.threads.filter((t) => !["done", "failed", "archived"].includes(t.status)).length);
const text = computed(() => {
  if (summary.value.state === "draft") return $t("里程碑等你确认");
  if (summary.value.state === "ready") return $t("里程碑 {done}/{total}", { done: summary.value.done, total: summary.value.total });
  return $t("任务 {n}", { n: activeCount.value });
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
