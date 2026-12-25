<script setup lang="ts">
import { $t } from "@/i18n";
/**
 * The phone header's right-hand round button on project pages: the project overview (讨论串 /
 * 资料库 / 定时任务, MobileOverview), with how many things wait on the user in this project. The
 * page decides what a click does (the chat opens the overview, a thread goes back to its list).
 */
import { ListTodo } from "lucide-vue-next";
import { computed } from "vue";
import { useWaiting } from "@/api/queries";
import { waitingCount } from "@/lib/inbox";
import { ROUND_BUTTON } from "./shell";

const props = defineProps<{ pid: string }>();
const emit = defineEmits<{ click: [] }>();
const waiting = useWaiting(() => props.pid);
const count = computed(() => waitingCount(waiting.data.value));
const label = computed(() => (count.value ? $t("讨论串和资料（{n} 个待你处理）", { n: count.value }) : $t("讨论串和资料")));
</script>

<template>
  <button type="button" :aria-label="label" :title="label" :class="[ROUND_BUTTON, 'relative', $slots.default && '!w-auto min-w-11 gap-1 px-3']" data-overview-button @click="emit('click')">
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
