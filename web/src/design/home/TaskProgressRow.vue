<script setup lang="ts">
// One structured task row inside a milestone (or in the grouped task list of an old project):
// shows #no, title, derived status (from lib/phase.ts), structured step / blocker / result,
// and compact PR / deliverable tags. Never displays lead chat messages.
import { GitPullRequest, Package } from "lucide-vue-next";
import { computed } from "vue";
import type { QuestionView, ThreadView } from "@/api/views";
import ThreadMark from "@/components/app/ThreadMark.vue";
import { ctxThread } from "@/lib/contextAttrs";
import { cn } from "@/lib/utils";
import { structuredTaskInfo } from "./state";

const props = defineProps<{
  pid: string;
  thread: ThreadView;
  waitingMap?: Map<number, QuestionView>;
  extraDeliverables?: number;
  compact?: boolean;
}>();

const emit = defineEmits<{ open: [no: number] }>();

const info = computed(() => structuredTaskInfo(props.thread, props.waitingMap, props.extraDeliverables ?? 0));
const TAG = "inline-flex h-[18px] shrink-0 items-center gap-1 rounded border border-border bg-raised/60 px-1.5 text-[11px] leading-none text-muted-foreground";
</script>

<template>
  <button
    type="button"
    v-bind="ctxThread({ project_id: pid, no: thread.no })"
    class="flex w-full flex-col gap-1 px-3.5 py-2.5 text-left transition-colors hover:bg-raised/60 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring"
    :data-task-row="thread.no"
    @click="emit('open', thread.no)"
  >
    <span class="flex min-w-0 items-center gap-2">
      <ThreadMark :thread="thread" :mark="info.phase.mark" class="!mt-0" />
      <span class="shrink-0 font-mono text-xs text-muted-foreground">#{{ thread.no }}</span>
      <span :class="cn('min-w-0 flex-1 truncate text-[13.5px] font-medium', info.phase.id === 'done' ? 'text-foreground/80' : 'text-foreground')">
        {{ thread.title }}
      </span>
      <span v-if="info.prNumber" :class="TAG" :title="`PR #${info.prNumber}`">
        <GitPullRequest class="size-2.5" :stroke-width="2" />
        <span class="font-mono">PR #{{ info.prNumber }}</span>
      </span>
      <span v-if="info.deliverables > 0" :class="TAG" :title="`${info.deliverables} 个交付物`">
        <Package class="size-2.5" :stroke-width="2" />
        <span>{{ compact ? info.deliverables : `${info.deliverables} 个交付物` }}</span>
      </span>
      <span class="shrink-0 text-xs font-medium" :style="{ color: info.look.tone }">{{ info.look.label }}</span>
    </span>
    <span
      :class="
        cn(
          'at-wrap line-clamp-2 pl-6 text-xs leading-[18px]',
          info.tone === 'warn'
            ? 'text-[#C2570C] dark:text-warn'
            : info.tone === 'bad'
              ? 'text-destructive'
              : 'text-muted-foreground',
        )
      "
      :title="info.text"
    >
      {{ info.text }}
    </span>
  </button>
</template>
