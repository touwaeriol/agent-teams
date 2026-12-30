<script setup lang="ts">
// Shared sub-agent run card used in both the thread 子代理 panel and the Office views:
// state dot, handle (with optional #thread_no prefix), role tag, title, status/warning badge,
// runtime/model/node/duration/cost, queue reason or live progress, branch/commits/checks/merge state,
// and quick actions (查看输出 / 发消息 / 取消).
import { $t } from "@/i18n";
import { GitBranch, GitMerge } from "lucide-vue-next";
import { computed, onBeforeUnmount } from "vue";
import { RouterLink } from "vue-router";
import type { QuestionView } from "@/api/views";
import AgentBrowser from "@/components/browser/AgentBrowser.vue";
import { markdownText } from "@/lib/markdown";
import { cn } from "@/lib/utils";
import LiveDot from "../LiveDot.vue";
import {
  defLine,
  errorKindLabel,
  isTimeoutWarn,
  resultFacts,
  runActive,
  runBusy,
  runDuration,
  runLook,
  runMessageable,
  runTimeLabel,
  type AgentRun,
} from "./agents";

const props = defineProps<{
  run: AgentRun;
  now: number;
  compact?: boolean;
  pid?: string;
  showThread?: boolean;
  threadTitle?: string;
  selected?: boolean;
  roleTitle?: string;
  roleColor?: string;
  waitingQuestion?: QuestionView | null;
}>();
const emit = defineEmits<{ output: []; message: []; cancel: []; menu: [] }>();

const look = computed(() => runLook(props.run.status));
const duration = computed(() => (props.showThread ? runTimeLabel(props.run, props.now) : runDuration(props.run, props.now)));
const facts = computed(() => resultFacts(props.run.result));
const timeoutWarn = computed(() => isTimeoutWarn(props.run, props.now));
const resolvedThreadTitle = computed(() => props.threadTitle || props.run.thread_title || "");
const threadHref = computed(() =>
  props.pid && props.run.thread_no ? `/projects/${props.pid}/threads/${props.run.thread_no}` : "",
);

/** In a task's own list: across tasks each card would ask for another task's browsers. */
const browserPid = computed(() => (!props.showThread && runActive(props.run) ? props.pid : undefined));

// Long press opens the menu on touch screens (pointer held 500 ms without moving).
let hold: ReturnType<typeof setTimeout> | null = null;
let at: { x: number; y: number } | null = null;
let held = false;
function press(e: PointerEvent) {
  if (!props.compact || e.pointerType === "mouse") return;
  held = false;
  at = { x: e.clientX, y: e.clientY };
  hold = setTimeout(() => ((held = true), emit("menu")), 500);
}
function release() {
  if (hold) clearTimeout(hold);
  hold = null;
}
function move(e: PointerEvent) {
  if (at && Math.hypot(e.clientX - at.x, e.clientY - at.y) > 10) release();
}
function tap() {
  if (!held) emit("output");
}
onBeforeUnmount(release);
</script>

<template>
  <div
    v-if="compact"
    role="button"
    tabindex="0"
    :class="
      cn(
        'flex min-h-[44px] select-none items-center gap-2 rounded-lg border bg-panel px-3 py-2 text-[13px] transition-colors',
        selected && 'border-brand bg-brand/10',
      )
    "
    :data-agent="run.handle"
    @pointerdown="press"
    @pointerup="release"
    @pointercancel="release"
    @pointermove="move"
    @click="tap"
    @keydown.enter="emit('output')"
    @contextmenu.prevent="emit('menu')"
  >
    <LiveDot :color="look.tone" :on="runBusy(run)" :size="7" />
    <RouterLink
      v-if="showThread && run.thread_no && threadHref"
      :to="threadHref"
      class="inline-flex max-w-[160px] shrink-0 items-center gap-1 rounded border bg-raised/70 px-1.5 py-0.5 text-xs text-muted-foreground hover:border-brand/50 hover:text-foreground"
      data-thread-link
      @click.stop
    >
      <span class="shrink-0 font-mono font-semibold text-brand">#{{ run.thread_no }}</span>
      <span v-if="resolvedThreadTitle" class="truncate">{{ resolvedThreadTitle }}</span>
    </RouterLink>
    <span v-else-if="showThread && run.thread_no" class="shrink-0 font-mono text-xs text-brand">#{{ run.thread_no }}/{{ run.handle }}</span>
    <span class="min-w-0 flex-1 truncate">{{ run.title || run.handle }}</span>
    <span v-if="waitingQuestion" class="shrink-0 rounded-full bg-[hsl(var(--warn)/0.15)] px-1.5 py-0.5 text-[10px] font-medium text-[hsl(var(--warn))]">{{ $t("等你处理") }}</span>
    <span v-else-if="timeoutWarn" class="shrink-0 rounded-full bg-destructive/12 px-1.5 py-0.5 text-[10px] font-medium text-destructive">{{ $t("超时预警") }}</span>
    <AgentBrowser v-if="browserPid" :cid="run.thread_id" :pid="browserPid" :handle="run.handle" mark />
    <span v-if="duration" class="shrink-0 text-[11px] text-muted-foreground">{{ duration }}</span>
    <span v-if="run.node_name" class="max-w-[28%] shrink-0 truncate text-[11px] text-muted-foreground">{{ run.node_name }}</span>
  </div>

  <div
    v-else
    :class="
      cn(
        'flex cursor-pointer flex-col gap-1.5 rounded-lg border bg-panel px-3.5 py-2.5 transition-colors hover:bg-raised/45',
        selected && 'border-brand bg-brand/10',
        timeoutWarn && !selected && 'border-destructive/40',
      )
    "
    :data-agent="run.handle"
    @click="emit('output')"
    @contextmenu.prevent="emit('menu')"
  >
    <div class="flex flex-wrap items-center gap-2 text-[13px]">
      <LiveDot :color="look.tone" :on="runBusy(run)" :size="7" />
      <span class="font-mono font-semibold">{{ run.handle }}</span>
      <RouterLink
        v-if="showThread && run.thread_no && threadHref"
        :to="threadHref"
        :title="`#${run.thread_no} ${resolvedThreadTitle}`.trim()"
        class="inline-flex max-w-[200px] items-center gap-1 rounded-md border bg-raised/70 px-1.5 py-0.5 text-[11.5px] text-muted-foreground transition-colors hover:border-brand/50 hover:bg-brand/10 hover:text-foreground sm:max-w-[260px]"
        data-thread-link
        @click.stop
      >
        <span class="shrink-0 font-mono font-semibold text-brand">#{{ run.thread_no }}</span>
        <span v-if="resolvedThreadTitle" class="truncate">{{ resolvedThreadTitle }}</span>
      </RouterLink>
      <span
        v-else-if="showThread && run.thread_no"
        class="inline-flex max-w-[200px] items-center gap-1 rounded-md border bg-raised/70 px-1.5 py-0.5 text-[11.5px] text-muted-foreground sm:max-w-[260px]"
      >
        <span class="shrink-0 font-mono font-semibold text-brand">#{{ run.thread_no }}</span>
        <span v-if="resolvedThreadTitle" class="truncate">{{ resolvedThreadTitle }}</span>
      </span>
      <span
        v-if="roleTitle"
        class="rounded border-l-2 bg-raised px-1.5 py-0.5 text-[11px] text-muted-foreground"
        :style="{ borderLeftColor: roleColor || '#4C7BD0' }"
      >
        {{ roleTitle }} · {{ run.def_name }}
      </span>
      <span class="min-w-[140px] flex-1 truncate font-medium" :title="run.title">{{ run.title }}</span>
      <span v-if="waitingQuestion" class="inline-flex shrink-0 items-center gap-1 rounded-full bg-[hsl(var(--warn)/0.15)] px-2 py-0.5 text-[11px] font-medium text-[hsl(var(--warn))]">
        <span class="size-1.5 rounded-full bg-current" aria-hidden="true" />
        {{ waitingQuestion.kind === "approval" ? $t("等你审批") : $t("等你回复") }}
      </span>
      <span v-else-if="timeoutWarn" class="inline-flex shrink-0 items-center gap-1 rounded-full bg-destructive/12 px-2 py-0.5 text-[11px] font-medium text-destructive">
        <span class="size-1.5 rounded-full bg-current" aria-hidden="true" />
        {{ $t("超时预警") }}
      </span>
      <span v-else class="shrink-0 rounded-full px-2 py-0.5 text-[11px] font-medium" :class="look.badgeClass">
        {{ look.label }}
      </span>
    </div>

    <div class="flex flex-wrap items-center gap-x-1.5 gap-y-0.5 text-xs text-muted-foreground">
      <span class="truncate">{{ defLine(run) }}</span>
      <span v-if="run.node_name">· <code class="font-mono text-[11.5px]">{{ run.node_name }}</code></span>
      <span v-if="duration">· {{ duration }}</span>
      <span v-if="run.read_only">· {{ $t("只读") }}</span>
      <span v-if="run.usage?.cost_usd">· ${{ run.usage.cost_usd.toFixed(2) }}</span>
    </div>

    <span v-if="run.status === 'queued' && run.queue_reason" class="at-wrap rounded-md bg-[hsl(var(--warn)/0.12)] px-2.5 py-1 text-xs text-[hsl(var(--warn))]" data-queue-reason>{{ run.queue_reason }}</span>
    <span v-else-if="run.progress && runActive(run)" class="at-wrap rounded-md bg-raised px-2.5 py-1 text-xs text-foreground" data-progress-line>{{ markdownText(run.progress) }}</span>
    <span v-else-if="run.result?.summary && !runActive(run) && !run.error_kind" class="at-wrap line-clamp-2 text-xs text-muted-foreground">{{ markdownText(run.result.summary) }}</span>

    <AgentBrowser v-if="browserPid" :cid="run.thread_id" :pid="browserPid" :handle="run.handle" />

    <span v-if="run.error_kind" class="at-wrap text-xs text-destructive" data-error-kind>
      {{ errorKindLabel(run.error_kind) }}<template v-if="run.result?.summary"> — {{ markdownText(run.result.summary) }}</template>
    </span>

    <div class="flex flex-wrap items-center justify-between gap-2 pt-0.5">
      <span v-if="run.branch || facts || run.merged" class="flex min-w-0 flex-wrap items-center gap-x-2.5 gap-y-0.5 font-mono text-[11px] text-muted-foreground">
        <span v-if="run.branch" class="flex min-w-0 items-center gap-1 truncate"><GitBranch class="size-3 shrink-0" />{{ run.branch }}</span>
        <span v-for="s in facts?.shas ?? []" :key="s">{{ s }}</span>
        <span v-if="facts?.checks" :class="cn(facts.checksOk ? 'text-[#2E7D4F] dark:text-[#5FD08A]' : 'text-destructive')">{{ facts.checks }}</span>
        <span v-if="run.merged" class="flex items-center gap-0.5 font-sans font-medium text-[#2E7D4F] dark:text-[#5FD08A]"><GitMerge class="size-3" />{{ $t("已合并") }}</span>
        <span v-else-if="run.status === 'completed' && !run.read_only" class="font-sans text-[hsl(var(--warn))]">{{ $t("待组长合并") }}</span>
      </span>
      <span v-else />

      <span class="flex items-center gap-1.5" @click.stop>
        <button type="button" class="h-7 rounded-md border bg-panel px-2.5 text-xs hover:bg-raised" @click="emit('output')">{{ $t("查看输出") }}</button>
        <button v-if="runMessageable(run)" type="button" class="h-7 rounded-md border bg-panel px-2.5 text-xs hover:bg-raised" @click="emit('message')">{{ $t("发消息") }}</button>
        <button v-if="runActive(run)" type="button" class="h-7 rounded-md border bg-panel px-2.5 text-xs text-destructive hover:bg-raised" @click="emit('cancel')">{{ $t("取消") }}</button>
      </span>
    </div>
  </div>
</template>
