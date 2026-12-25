<script setup lang="ts">
/** 手机统筹页右上角按钮里的内容：里程碑 1/3，点开是进展。手机上没有悬浮的地方，不盖住聊天。 */
import { Flag, ListTodo } from "lucide-vue-next";
import { computed } from "vue";
import { planOf } from "../plan";

const props = defineProps<{ pid: string }>();
const plan = computed(() => planOf(props.pid));
</script>

<template>
  <template v-if="plan.state === 'ready'">
    <Flag class="size-[17px]" :stroke-width="1.9" aria-hidden="true" />
    <span class="text-[13px] font-medium tabular-nums" aria-label="里程碑">{{ plan.milestones.filter((m) => m.status === "done").length }}/{{ plan.milestones.length }}</span>
  </template>
  <ListTodo v-else class="size-5" :stroke-width="1.8" />
</template>
