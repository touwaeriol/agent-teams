<script setup lang="ts">
import { $t } from "@/i18n";
/** The right panel with one thread open (or a note when it is gone or cannot be read). */
import { computed, watch } from "vue";
import { useThreadByNo, useWaiting } from "@/api/queries";
import type { ThreadView } from "@/api/views";
import ThreadDetail from "@/components/app/thread/ThreadDetail.vue";
import type { ThreadViewId } from "@/components/app/threadMenu";
import EmptyState from "@/components/common/EmptyState.vue";
import Loading from "@/components/common/Loading.vue";
import { threadNav } from "@/components/app/thread/detail";
import { listOrder, loadFolded } from "@/lib/threadList";
import { listFilterOf, listView } from "@/lib/threadListView";
import { threadPath, waitingIndex } from "./logic";

const props = defineProps<{ pid: string; no: number; view: ThreadViewId | null; threads: ThreadView[]; userId: string }>();
const emit = defineEmits<{ view: [view: ThreadViewId | null]; back: []; close: []; missing: [] }>();
// Not from `threads`: a thread opened at its address shows before the whole list arrives.
const { thread, missing, isLoading: loading } = useThreadByNo(() => props.pid, () => props.no);
watch(missing, (gone) => gone && emit("missing"), { immediate: true });
const full = computed(() => `/projects/${props.pid}/threads/${props.no}/full`);
const waiting = useWaiting(() => props.pid);
/** 上一个 / 下一个任务: the list as the panel shows it (groups, search, filters, folds). */
const nav = computed(() => {
  const order = listOrder(props.threads, props.no, listFilterOf(listView(props.pid)), waitingIndex(waiting.data.value?.questions), loadFolded(props.userId));
  return threadNav(order, props.no, (n) => threadPath(props.pid, n));
});
</script>

<template>
  <Loading v-if="loading" class="py-16" />
  <EmptyState v-else-if="!thread" :title="missing ? $t('找不到任务 #{no}', { no }) : $t('读取失败')" :description="missing ? $t('它可能已被删除。') : undefined">
    <template #action>
      <button type="button" class="text-[13px] underline-offset-2 hover:underline" @click="emit('back')">{{ $t("回到任务列表") }}</button>
    </template>
  </EmptyState>
  <ThreadDetail
    v-else
    :key="thread.id"
    :pid="pid"
    :thread="thread"
    :view="view"
    :full-href="full"
    :nav="nav"
    :expand="{ to: full, label: $t('全屏打开') }"
    @view="(v) => emit('view', v)"
    @back="emit('back')"
    @close="emit('close')"
  />
</template>
