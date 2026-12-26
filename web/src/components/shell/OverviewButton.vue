<script setup lang="ts">
import { $t } from "@/i18n";
/**
 * The phone header's right-hand round button on project pages: the project overview (任务 /
 * 资料库 / 定时任务, MobileOverview), with the server's waiting count for this project.
 */
import { ListTodo } from "lucide-vue-next";
import { computed } from "vue";
import { useProject, useProjects, useWaiting } from "@/api/queries";
import { ROUND_BUTTON } from "./shell";

const props = defineProps<{ pid: string }>();
const emit = defineEmits<{ click: [] }>();
const waiting = useWaiting(() => props.pid);
const project = useProject(() => props.pid);
const projects = useProjects();
const count = computed(() => {
  if (Array.isArray(waiting.data.value?.items)) return waiting.data.value.items.length;
  const p = project.data.value ?? projects.data.value?.find((x) => x.id === props.pid);
  return p?.waiting ?? 0;
});
const label = computed(() => (count.value ? $t("任务和资料（{n} 个待你处理）", { n: count.value }) : $t("任务和资料")));
</script>

<template>
  <button
    type="button"
    :aria-label="label"
    :title="label"
    :class="[ROUND_BUTTON, 'relative has-[[data-pill]]:!w-auto has-[[data-pill]]:min-w-11 has-[[data-pill]]:px-3']"
    data-overview-button
    @click="emit('click')"
  >
    <slot><ListTodo class="size-5" :stroke-width="1.8" /></slot>
    <span
      v-if="count"
      class="absolute -right-1 -top-1 flex h-[18px] min-w-[18px] items-center justify-center rounded-full bg-[#C8622A] px-1 text-[11px] font-semibold tabular-nums text-white"
      data-waiting-badge
    >
      {{ count > 99 ? "99+" : count }}
    </span>
  </button>
</template>
