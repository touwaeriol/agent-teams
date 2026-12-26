<script setup lang="ts">
/** Phone coordinator header's overview button slot: shows 里程碑 done/total without floating over chat. */
import { Flag, ListTodo } from "lucide-vue-next";
import { computed } from "vue";
import { useMilestones, useProject } from "@/api/queries";
import { $t } from "@/i18n";
import { milestoneSummary } from "./panelView";

const props = defineProps<{ pid: string }>();
const project = useProject(() => props.pid);
const milestones = useMilestones(() => props.pid);
const summary = computed(() => milestoneSummary(project.data.value, milestones.data.value));
</script>

<template>
  <template v-if="summary.state === 'ready'">
    <Flag class="size-[17px]" :stroke-width="1.9" aria-hidden="true" />
    <span class="text-[13px] font-medium tabular-nums" :aria-label="$t('里程碑')">{{ summary.done }}/{{ summary.total }}</span>
  </template>
  <ListTodo v-else class="size-5" :stroke-width="1.8" />
</template>
