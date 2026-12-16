<script setup lang="ts">
// The 对话 tab of a run, in the order things happened, like a Claude Code session: the instruction
// and later messages as bubbles, thinking and tool calls as folded rows (3+ finished reads in a row
// as one 探索 row), replies as Markdown, then the live stream, an open question and the result.
// Follows the bottom while the reader is there; reading further up shows a ↓ button instead.
import { $t } from "@/i18n";
import { ArrowDown, Brain, FileSearch } from "lucide-vue-next";
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from "vue";
import { openEventStream } from "@/api/sse";
import type { QuestionView } from "@/api/views";
import Markdown from "@/components/Markdown.vue";
import Dot from "@/components/app/Dot.vue";
import FoldRow from "@/components/app/FoldRow.vue";
import MessageDeliverables from "@/components/app/MessageDeliverables.vue";
import Spin from "@/components/app/Spin.vue";
import WaitingCard from "@/components/app/cards/WaitingCard.vue";
import { isNativeClient } from "@/lib/runtimeOrigin";
import { clock, cn } from "@/lib/utils";
import AgentInboundBubble from "./AgentInboundBubble.vue";
import AgentToolRow from "./AgentToolRow.vue";
import {
  appendTail,
  errorKindLabel,
  resultFacts,
  runActive,
  runBusy,
  runLook,
  sessionStreamPath,
  type AgentRunEntry,
} from "./agents";
import {
  chatItems,
  followAfterScroll,
  formatToolDuration,
  lastReply,
  mergeStreamEntries,
  resolveEntries,
  showsLegacyNotice,
  streamRemainder,
  summaryEntry,
  type AgentRunDetailWithSource,
  type ChatItem,
  type StreamEntriesFrame,
} from "./chatStream";

const props = defineProps<{
  run: AgentRunDetailWithSource;
  tid: string;
  pid?: string;
  threadNo?: number | null;
  question?: QuestionView | null;
  activities?: { at: string; text: string }[];
}>();

const SPEAKER = "#C8622A";
// Entries the session stream sent (newer nodes); null until the first frame, kept after the end until the archive is in.
const streamEntries = ref<AgentRunEntry[] | null>(null);
watch(
  () => props.run.id,
  () => (streamEntries.value = null),
);
const resolved = computed(() => resolveEntries(props.run, props.activities ?? [], streamEntries.value));
const legacyNotice = computed(() => showsLegacyNotice(props.run, resolved.value.source));
const entries = computed(() => resolved.value.entries);
const items = computed<ChatItem[]>(() => {
  const out = chatItems(entries.value);
  const summary = summaryEntry(props.run, entries.value);
  return summary ? [...out, { type: "reply", key: "summary", entry: summary, summary: true }] : out;
});
const firstBubble = computed(() => items.value.find((i) => i.type === "bubble")?.key);
const busy = computed(() => runBusy(props.run));
const speaker = computed(() => `${props.run.handle}${props.run.def_name ? ` (${props.run.def_name})` : ""}`);
const done = computed(() => !runActive(props.run));
const look = computed(() => runLook(props.run.status));
const facts = computed(() => resultFacts(props.run.result));
const inputs = computed(() => props.run.inputs ?? {});

// Live stream: deltas since this view opened (an older server's busy run starts from its saved tail).
const streamed = ref("");
const live = computed(() => (busy.value ? streamRemainder(streamed.value, lastReply(entries.value)) : ""));
let closeStream: (() => void) | null = null;
const stopStream = () => (closeStream?.(), (closeStream = null));
watch(
  () => (busy.value ? props.run.session_id : null),
  (sid) => {
    stopStream();
    streamed.value = resolved.value.synthesized && sid ? (props.run.output_tail ?? "") : "";
    if (!sid || (typeof EventSource === "undefined" && !isNativeClient())) return;
    closeStream = openEventStream({
      url: sessionStreamPath(sid),
      events: ["delta", "entries"],
      onEvent: (type, data) => {
        if (type === "entries") streamEntries.value = mergeStreamEntries(streamEntries.value, data as StreamEntriesFrame);
        else streamed.value = appendTail(streamed.value, (data as { text?: string }).text ?? "");
      },
      onState: () => {},
    });
  },
  { immediate: true },
);

// Follow the bottom.
const scroller = ref<HTMLElement | null>(null);
const content = ref<HTMLElement | null>(null);
const following = ref(true);
let settleUntil = 0;
function toBottom(smooth = false) {
  const el = scroller.value;
  if (!el) return;
  if (smooth && typeof el.scrollTo === "function") {
    settleUntil = Date.now() + 600;
    el.scrollTo({ top: el.scrollHeight, behavior: "smooth" });
  } else el.scrollTop = el.scrollHeight;
}
function onScroll() {
  const el = scroller.value;
  if (!el) return;
  const fromBottom = el.scrollHeight - el.scrollTop - el.clientHeight;
  if (Date.now() < settleUntil && fromBottom > 1) return;
  following.value = followAfterScroll(fromBottom, following.value);
}
function jump() {
  following.value = true;
  toBottom(true);
}
const follow = () => following.value && toBottom(true);
let sizer: ResizeObserver | null = null;
onMounted(() => {
  void nextTick(() => toBottom());
  if (typeof ResizeObserver !== "function" || !content.value) return;
  sizer = new ResizeObserver(follow);
  sizer.observe(content.value);
});
watch(() => [items.value.length, live.value.length, props.question?.id], () => void nextTick(follow), { flush: "post" });
onBeforeUnmount(() => {
  stopStream();
  sizer?.disconnect();
});

const preview = (e: AgentRunEntry) => e.content.replace(/\s+/g, " ").trim();
</script>

<template>
  <div class="relative flex min-h-0 flex-1 flex-col" data-agent-chat>
    <div ref="scroller" class="scroll-thin min-h-0 flex-1 overflow-y-auto overflow-x-hidden overscroll-y-contain" data-chat-scroller @scroll.passive="onScroll">
      <div ref="content" class="flex flex-col gap-3.5 p-4">
        <p v-if="legacyNotice" class="at-wrap m-0 rounded-lg bg-raised px-3 py-1.5 text-center text-xs text-muted-foreground" data-legacy-notice>
          {{ $t("完整过程记录不可用或已过期，仅显示指令、工具摘要和结果") }}
        </p>
        <template v-for="it in items" :key="it.key">
          <AgentInboundBubble v-if="it.type === 'bubble'" :entry="it.entry" :long="it.long" :thread-no="threadNo" :instruction="it.key === firstBubble">
            <div
              v-if="it.key === firstBubble && (inputs.files?.length || inputs.deliverables?.length || inputs.from_agents?.length)"
              class="flex flex-wrap gap-1.5 border-t border-dashed pt-2 font-mono text-[11px] text-muted-foreground"
            >
              <span v-for="f in inputs.files ?? []" :key="`f-${f}`" class="rounded bg-panel px-1.5 py-0.5">{{ f }}</span>
              <span v-for="d in inputs.deliverables ?? []" :key="`d-${d}`" class="rounded bg-panel px-1.5 py-0.5">{{ d }}</span>
              <span v-for="a in inputs.from_agents ?? []" :key="`a-${a}`" class="rounded bg-panel px-1.5 py-0.5">← {{ a }}</span>
            </div>
          </AgentInboundBubble>

          <FoldRow v-else-if="it.type === 'thinking'" :icon="Brain" :foldable="Boolean(it.entry.content)" :time="clock(it.entry.created_at)" data-thinking>
            <span class="shrink-0 text-xs font-medium">{{ $t("思考过程") }}</span>
            <span v-if="it.entry.content" class="min-w-0 flex-1 truncate text-xs text-muted-foreground/80">{{ preview(it.entry) }}</span>
            <template #body>
              <p class="at-wrap m-0 whitespace-pre-wrap text-xs leading-relaxed text-muted-foreground">{{ it.entry.content }}</p>
            </template>
          </FoldRow>

          <AgentToolRow v-else-if="it.type === 'tool'" :entry="it.entry" :live="busy" />

          <FoldRow v-else-if="it.type === 'explore'" :icon="FileSearch" data-explore>
            <span class="shrink-0 text-xs font-semibold text-foreground">{{ $t("探索了 {n} 个文件", { n: it.tools.length }) }}</span>
            <span class="min-w-0 flex-1 truncate font-mono text-xs text-muted-foreground">{{ it.preview }}</span>
            <span class="flex shrink-0 items-center gap-1 text-xs tabular-nums">
              <span class="text-ok">✓</span>
              <span v-if="formatToolDuration(it.durationMs)" class="text-muted-foreground/70">{{ formatToolDuration(it.durationMs) }}</span>
            </span>
            <template #body>
              <div class="flex flex-col gap-0.5">
                <AgentToolRow v-for="t in it.tools" :key="t.id" :entry="t" />
              </div>
            </template>
          </FoldRow>

          <article v-else-if="it.type === 'reply'" class="flex flex-col gap-2" data-reply :data-summary="it.summary ? '' : undefined">
            <span class="flex items-center gap-1.5 text-xs text-muted-foreground">
              <Dot :color="SPEAKER" :size="8" />
              {{ speaker }}<template v-if="it.entry.created_at"> · {{ clock(it.entry.created_at) }}</template>
              <span v-if="it.summary" class="rounded-[5px] bg-ok/10 px-1.5 text-[11.5px] leading-[18px] text-ok">{{ $t("交付总结") }}</span>
            </span>
            <Markdown :source="it.entry.content" class="text-[13.5px] leading-6" />
            <MessageDeliverables v-if="pid" :pid="pid" :source="it.entry.content" />
          </article>

          <p v-else :class="cn('at-wrap m-0 text-center text-xs', it.entry.role === 'error' ? 'text-destructive' : 'text-muted-foreground')" data-system-line>
            {{ it.entry.content }}<template v-if="it.entry.created_at"> · {{ clock(it.entry.created_at) }}</template>
          </p>
        </template>

        <article v-if="live" class="flex flex-col gap-2" data-live-reply>
          <span class="flex items-center gap-1.5 text-xs text-muted-foreground">
            <Dot :color="SPEAKER" :size="8" />
            {{ speaker }}
            <span class="rounded-[5px] bg-[#2E7D4F]/12 px-1.5 text-[11px] font-semibold leading-[18px] text-[#2E7D4F] dark:text-[#5FD08A]">● {{ $t("实时") }}</span>
          </span>
          <Markdown :source="live" class="text-[13.5px] leading-6" />
          <span class="inline-block h-3.5 w-1.5 animate-pulse rounded-[1px] bg-foreground/60" aria-hidden="true" />
        </article>

        <div v-if="run.status === 'queued' && run.queue_reason" class="at-wrap self-center rounded-lg bg-[hsl(var(--warn)/0.12)] px-3 py-1.5 text-xs text-[hsl(var(--warn))]" data-queue-line>
          {{ $t("排队中：{reason}", { reason: run.queue_reason }) }}
        </div>
        <div v-else-if="busy && !live" class="flex items-center gap-2 text-xs text-muted-foreground" data-working-line>
          <Spin color="currentColor" :size="11" />
          <span class="at-wrap min-w-0">{{ run.progress || $t("{name} 正在工作…", { name: run.handle }) }}</span>
        </div>

        <div v-if="question && pid" class="rounded-xl border border-[hsl(var(--warn)/0.45)] bg-background p-3" data-chat-question>
          <WaitingCard :cid="question.conversation_id || tid" :pid="pid" :question="question" />
        </div>

        <div v-if="done" class="flex flex-wrap items-center gap-1.5 border-t border-dashed pt-3 text-xs" data-result-bar>
          <span :class="cn('rounded-full px-2 py-0.5 font-medium', look.badgeClass)">{{ run.status === "completed" ? "✓" : "✕" }} {{ look.label }}</span>
          <span v-if="run.error_kind" class="text-destructive">{{ errorKindLabel(run.error_kind) }}</span>
          <span v-for="sha in facts?.shas ?? []" :key="sha" class="rounded bg-raised px-1.5 py-0.5 font-mono text-[11px]">{{ sha }}</span>
          <span v-if="facts?.checks" :class="facts.checksOk ? 'text-ok' : 'text-destructive'">{{ facts.checks }}</span>
        </div>
      </div>
    </div>
    <button
      v-if="!following"
      type="button"
      :aria-label="$t('回到底部')"
      class="absolute bottom-3 right-3 flex size-8 items-center justify-center rounded-full border bg-panel text-muted-foreground shadow-md hover:bg-raised hover:text-foreground"
      data-jump-bottom
      @click="jump"
    >
      <ArrowDown class="size-4" />
    </button>
  </div>
</template>
