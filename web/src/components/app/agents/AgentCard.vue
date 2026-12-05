<script setup lang="ts">
// One sub-agent run (#119): state dot, handle, title, what it is, node, duration, progress, why it
// queues, and its result (branch, shas, checks, merged). Wide: 输出 / 发消息 / 取消 on the card;
// compact (phones): state, title, duration and node only, long press (or right click) for the menu.
import { $t } from "@/i18n";
import { GitBranch, GitMerge } from "lucide-vue-next";
import { computed, onBeforeUnmount } from "vue";
import { cn } from "@/lib/utils";
import LiveDot from "../LiveDot.vue";
import { defLine, errorKindLabel, runActive, runBusy, runDuration, runLook, runMessageable, type AgentRun, resultFacts } from "./agents";

const props = defineProps<{ run: AgentRun; now: number; compact?: boolean }>();
const emit = defineEmits<{ output: []; message: []; cancel: []; menu: [] }>();
const look = computed(() => runLook(props.run.status));
const duration = computed(() => runDuration(props.run, props.now));
const facts = computed(() => resultFacts(props.run.result));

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
    class="flex min-h-[44px] select-none items-center gap-2 rounded-lg border px-3 py-2 text-[13px]"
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
    <span class="min-w-0 flex-1 truncate">{{ run.title || run.handle }}</span>
    <span v-if="duration" class="shrink-0 text-[11px] text-muted-foreground">{{ duration }}</span>
    <span v-if="run.node_name" class="max-w-[30%] shrink-0 truncate text-[11px] text-muted-foreground">{{ run.node_name }}</span>
  </div>
  <div v-else class="flex flex-col gap-1 rounded-lg border px-3 py-2.5" :data-agent="run.handle" @contextmenu.prevent="emit('menu')">
    <span class="flex items-center gap-2 text-[13px]">
      <LiveDot :color="look.tone" :on="runBusy(run)" :size="7" />
      <span class="font-mono font-medium">{{ run.handle }}</span>
      <span class="min-w-0 flex-1 truncate" :title="run.title">{{ run.title }}</span>
      <span class="shrink-0 text-[11px]" :style="{ color: look.tone }">{{ look.label }}</span>
    </span>
    <span class="flex flex-wrap gap-x-1 text-xs text-muted-foreground">
      <span class="truncate">{{ defLine(run) }}</span>
      <span v-if="run.node_name">· {{ run.node_name }}</span>
      <span v-if="duration">· {{ duration }}</span>
      <span v-if="run.read_only">· {{ $t("只读") }}</span>
    </span>
    <span v-if="run.status === 'queued' && run.queue_reason" class="text-xs text-[hsl(var(--warn))]" data-queue-reason>{{ run.queue_reason }}</span>
    <span v-else-if="run.progress && runActive(run)" class="at-wrap text-xs text-[#4A4843]" data-progress-line>{{ run.progress }}</span>
    <span v-if="run.error_kind" class="text-xs text-destructive" data-error-kind>{{ errorKindLabel(run.error_kind) }}</span>
    <span v-if="run.branch" class="flex flex-wrap items-center gap-x-2 font-mono text-[11px] text-[#8A877F]">
      <span class="flex min-w-0 items-center gap-1 truncate"><GitBranch class="size-3 shrink-0" />{{ run.branch }}</span>
      <span v-for="s in facts?.shas ?? []" :key="s">{{ s }}</span>
      <span v-if="facts?.checks" :class="cn(facts.checksOk ? 'text-[#2E7D4F]' : 'text-destructive')">{{ facts.checks }}</span>
      <span v-if="run.merged" class="flex items-center gap-0.5 text-[#2E7D4F]"><GitMerge class="size-3" />{{ $t("已合并") }}</span>
    </span>
    <span class="flex justify-end gap-1.5 pt-0.5">
      <button type="button" class="h-7 rounded-md border px-2 text-xs hover:bg-raised" @click="emit('output')">{{ $t("查看输出") }}</button>
      <button v-if="runMessageable(run)" type="button" class="h-7 rounded-md border px-2 text-xs hover:bg-raised" @click="emit('message')">{{ $t("发消息") }}</button>
      <button v-if="runActive(run)" type="button" class="h-7 rounded-md border px-2 text-xs text-destructive hover:bg-raised" @click="emit('cancel')">{{ $t("取消") }}</button>
    </span>
  </div>
</template>
