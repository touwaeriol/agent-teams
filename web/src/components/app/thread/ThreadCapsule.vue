<script setup lang="ts">
import { $t } from "@/i18n";
/** What the thread header's capsule shows: the status mark, a pin, "#12 标题" and the plan "2/7" (desktop capsule and the phone menu trigger). */
import { Pin } from "lucide-vue-next";
import { computed } from "vue";
import type { ThreadView } from "@/api/views";
import { mainProgress, threadMark } from "@/lib/threadList";
import ThreadMark from "../ThreadMark.vue";

const props = defineProps<{ thread: ThreadView; /** Only the number: the title has its own line below. */ short?: boolean }>();
const emit = defineEmits<{ rename: [] }>();
const mark = computed(() => threadMark(props.thread));
const progress = computed(() => mainProgress(props.thread));
</script>

<template>
  <ThreadMark :thread="thread" :mark="mark" class="!mt-0" />
  <Pin v-if="thread.pinned_at && !short" class="size-3 shrink-0 rotate-45 text-muted-foreground" :stroke-width="2" :aria-label="$t('已置顶')" />
  <span aria-current="page" class="truncate text-[13px] font-medium" @dblclick="emit('rename')">{{ short ? `#${thread.no}` : `#${thread.no} ${thread.title}` }}</span>
  <span v-if="progress" class="shrink-0 text-xs tabular-nums text-muted-foreground" :aria-label="$t('主任务完成 {label}', { label: progress.label })" data-progress="">{{ progress.label }}</span>
</template>
