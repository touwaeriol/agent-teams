<script setup lang="ts">
import { $t } from "@/i18n";
/**
 * The header's ✓: 标记为已解决 (thread status done, the ⋯ menu's 标记为已解决), at once with a 撤销
 * toast. A done thread shows it disabled as 已解决; hidden where it does not apply (failed, archived).
 * 归档 is in the ⋯ menu.
 */
import { CircleCheck } from "lucide-vue-next";
import { computed } from "vue";
import type { ThreadView } from "@/api/views";
import IconButton from "@/components/common/IconButton.vue";
import { useThreadLifecycle } from "./threadLifecycle";
import { menuItems } from "./threadMenu";

const props = defineProps<{ thread: ThreadView }>();
const life = useThreadLifecycle(() => props.thread);
const done = computed(() => props.thread.status === "done");
const can = computed(() => menuItems(props.thread).complete);
</script>

<template>
  <IconButton
    v-if="can || done"
    :label="done ? $t('已解决') : $t('标记为已解决')"
    :disabled="done || life.pending.value"
    :class="done ? 'cursor-default text-[#2E7D4F] hover:bg-transparent dark:text-[#5FB37F]' : undefined"
    data-resolve
    @click="life.run('resolve')"
  >
    <CircleCheck :stroke-width="1.8" />
  </IconButton>
</template>
