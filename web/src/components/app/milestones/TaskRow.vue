<script setup lang="ts">
// One task of a milestone: number, title, state, and the line under it (milestones.taskLine), with its PR and deliverables.
import { $t } from "@/i18n";
import { GitPullRequest, Package } from "lucide-vue-next";
import { computed } from "vue";
import type { ThreadView, WaitingItem } from "@/api/views";
import ThreadMark from "@/components/app/ThreadMark.vue";
import { ctxThread } from "@/lib/contextAttrs";
import { threadLook } from "@/lib/present";
import { deliverableCount, threadMark } from "@/lib/threadList";
import { cn } from "@/lib/utils";
import { isDone, taskLine, taskTone, type TaskLine } from "./milestones";

const props = defineProps<{ thread: ThreadView; waiting?: WaitingItem; compact?: boolean }>();
defineEmits<{ open: [no: number] }>();
const line = computed(() => taskLine(props.thread, props.waiting));
const deliverables = computed(() => deliverableCount(props.thread));
const LINE_TONE: Record<TaskLine["tone"], string> = { normal: "text-muted-foreground", warn: "text-warn", bad: "text-bad" };
const TAG = "inline-flex h-[18px] shrink-0 items-center gap-1 rounded border bg-raised/60 px-1.5 text-[11px] leading-none text-muted-foreground";
</script>

<template>
  <button
    type="button"
    v-bind="ctxThread(thread)"
    class="flex w-full flex-col gap-1 px-3.5 py-2.5 text-left transition-colors hover:bg-raised/60 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring"
    :data-task-row="thread.no"
    @click="$emit('open', thread.no)"
  >
    <span class="flex min-w-0 items-center gap-2">
      <ThreadMark :thread="thread" :mark="threadMark(thread)" class="!mt-0" />
      <span class="shrink-0 font-mono text-xs text-muted-foreground">#{{ thread.no }}</span>
      <span :class="cn('min-w-0 flex-1 truncate text-[13.5px] font-medium', isDone(thread) && 'text-foreground/80')">{{ thread.title }}</span>
      <span v-if="thread.pr_number && !compact" :class="cn(TAG, 'font-mono single:hidden')"><GitPullRequest class="size-2.5" :stroke-width="2" />PR #{{ thread.pr_number }}</span>
      <span v-if="deliverables" :class="TAG" :title="$t('{n} 个交付物', { n: deliverables })">
        <Package class="size-2.5" :stroke-width="2" />{{ deliverables }}<span v-if="!compact" class="single:hidden">{{ $t("个交付物") }}</span>
      </span>
      <span :class="cn('shrink-0 text-xs font-medium', taskTone(thread).text)">{{ threadLook(thread).label }}</span>
    </span>
    <span :class="cn('at-wrap line-clamp-2 pl-6 text-xs leading-[18px]', LINE_TONE[line.tone])" :title="line.text">{{ line.text }}</span>
  </button>
</template>
