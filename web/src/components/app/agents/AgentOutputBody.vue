<script setup lang="ts">
// Shared 4-tab Run Detail body (used inside AgentOutput drawer on both the thread panel and Office):
// 1. 时间线 (Timeline, live progress, instruction, result summary, live output stream + 打开会话全文)
// 2. 代码与产物 (Branch, commits, changed files from /files, deliverables, merge status)
// 3. 用量 (Tokens, cache hit %, cost, runtime/node/timeout metadata)
// 4. 同岗位历史 (Paginated /api/projects/{pid}/agents filtered by def_name, thread & status)
import { $t } from "@/i18n";
import { ArrowUpRight, Check, ChevronDown, ChevronRight, Copy, ExternalLink, FileCode2, GitBranch, GitMerge } from "lucide-vue-next";
import { computed, onBeforeUnmount, onMounted, ref, watch } from "vue";
import { RouterLink } from "vue-router";
import { threads as threadActions } from "@/api/actions";
import { useAction } from "@/api/mutations";
import {
  keys,
  useActorActivity,
  useAgent,
  useAgentFiles,
  useAgents,
  useProjectAgents,
  useThreadDeliverables,
  useThreads,
  useWaiting,
} from "@/api/queries";
import { openEventStream } from "@/api/sse";
import { isNativeClient } from "@/lib/runtimeOrigin";
import type { QuestionView } from "@/api/views";
import WaitingCard from "@/components/app/cards/WaitingCard.vue";
import Disclosure from "@/components/common/Disclosure.vue";
import Loading from "@/components/common/Loading.vue";
import StatCard from "@/components/common/StatCard.vue";
import { useNow } from "@/lib/useNow";
import { cn } from "@/lib/utils";
import AgentTranscriptDialog from "./AgentTranscriptDialog.vue";
import {
  appendTail,
  cacheHitPercent,
  defLine,
  errorKindLabel,
  foldTimeline,
  isTimeoutWarn,
  runActive,
  runBusy,
  runLook,
  runMessageable,
  runTimeLabel,
  sessionStreamPath,
  sortRuns,
  timeoutGraceText,
  type AgentRun,
  type AgentRunDetail,
  type TimelineTone,
} from "./agents";

export type RunDrawerTab = "timeline" | "files" | "usage" | "history";

const props = withDefaults(
  defineProps<{
    tid: string;
    handle: string;
    pid?: string;
    threadNo?: number | null;
    waitingQuestion?: QuestionView | null;
    focusMessage?: boolean;
    initialTab?: RunDrawerTab;
    showThreadLink?: boolean;
  }>(),
  {
    pid: undefined,
    threadNo: null,
    waitingQuestion: null,
    focusMessage: false,
    initialTab: "timeline",
    showThreadLink: false,
  },
);

const emit = defineEmits<{
  close: [];
  cancel: [run: AgentRunDetail];
  selectRun: [target: { tid: string; handle: string; title?: string; threadNo?: number | null }];
}>();

const tab = ref<RunDrawerTab>(props.initialTab);
watch(
  () => [props.tid, props.handle, props.initialTab] as const,
  ([, , nextTab]) => {
    tab.value = nextTab ?? "timeline";
    expandedGroups.value = new Set();
  },
);

const detail = useAgent(() => props.tid, () => props.handle);
const run = computed(() => detail.data.value);
const resolvedThreadNo = computed(() => props.threadNo ?? run.value?.thread_no ?? 0);
const now = useNow(() => Boolean(run.value && runActive(run.value)));
const look = computed(() => (run.value ? runLook(run.value.status) : null));
const timeoutWarn = computed(() => (run.value ? isTimeoutWarn(run.value, now.value) : false));

const activity = useActorActivity(() => props.tid, () => props.handle);
const lines = computed(() => activity.data.value?.items ?? []);

// Match open waiting question when pid is provided and prop wasn't passed directly.
const waiting = useWaiting(() => props.pid ?? "");
const openQuestion = computed<QuestionView | null>(() => {
  if (props.waitingQuestion) return props.waitingQuestion;
  const qs = waiting.data.value?.questions ?? [];
  const no = resolvedThreadNo.value;
  return qs.find((q) => q.status === "open" && q.thread_no === no && q.asker === props.handle) ?? null;
});

// Tab 2: Changed files & published deliverables (loaded on demand when files tab opens).
const filesQuery = useAgentFiles(
  () => props.tid,
  () => props.handle,
  () => tab.value === "files" && Boolean(run.value && !run.value.read_only),
);
const changedFiles = computed(() => filesQuery.data.value?.files ?? []);
const fileTotals = computed(() =>
  changedFiles.value.reduce(
    (acc, f) => ({ add: acc.add + (f.additions || 0), del: acc.del + (f.deletions || 0) }),
    { add: 0, del: 0 },
  ),
);
const threadDeliverables = useThreadDeliverables(
  () => props.pid ?? "",
  () => resolvedThreadNo.value,
  () => Boolean(props.pid && resolvedThreadNo.value > 0),
);
const runDeliverables = computed(() =>
  (threadDeliverables.data.value?.items ?? []).filter((d) => d.published_by === props.handle),
);

// Tab 4: Same-role historical runs across the project (or within the thread when pid is omitted).
const histThread = ref<string>("all");
const histStatus = ref<string>("all");
const projectThreads = useThreads(() => props.pid ?? "");
const statusParam = computed(() => {
  if (histStatus.value === "active") return "queued,starting,running,interrupted";
  if (histStatus.value === "completed") return "completed";
  if (histStatus.value === "bad") return "failed,timed_out,cancelled";
  return undefined;
});
const projectHist = useProjectAgents(
  () => props.pid ?? "",
  () => ({
    def_name: run.value?.def_name,
    thread_no: histThread.value !== "all" ? Number(histThread.value) : undefined,
    status: statusParam.value,
    limit: 20,
  }),
  () => tab.value === "history" && Boolean(props.pid && run.value?.def_name),
);
const localAgents = useAgents(() => (!props.pid && tab.value === "history" ? props.tid : undefined));
const historyRuns = computed<AgentRun[]>(() => {
  if (props.pid) {
    return (projectHist.data.value?.pages ?? []).flatMap((p) => p.runs ?? []);
  }
  const def = run.value?.def_name;
  return sortRuns((localAgents.data.value?.items ?? []).filter((x) => !def || x.def_name === def));
});

// Timeline folding + group expansion.
const timelineEntries = computed(() => (run.value ? foldTimeline(run.value.timeline, run.value, lines.value) : []));
const expandedGroups = ref<Set<string>>(new Set());
function toggleGroup(key: string) {
  const next = new Set(expandedGroups.value);
  if (next.has(key)) next.delete(key);
  else next.add(key);
  expandedGroups.value = next;
}

const DOT_TONE: Record<TimelineTone, string> = {
  info: "bg-[#2F6FDB] dark:bg-[#7AA8FF]",
  ok: "bg-[#2E7D4F] dark:bg-[#5FD08A]",
  warn: "bg-[hsl(var(--warn))]",
  bad: "bg-destructive",
  brand: "bg-brand",
  purple: "bg-[#6E56CF] dark:bg-[#B49CF2]",
  muted: "bg-muted-foreground/60",
};

// Live output stream while busy.
const live = ref("");
watch(
  () => run.value?.output_tail,
  (t) => (live.value = t ?? ""),
  { immediate: true },
);
let closeStream: (() => void) | null = null;
const stopStream = () => (closeStream?.(), (closeStream = null));
watch(
  () => (run.value && runBusy(run.value) ? run.value.session_id : null),
  (sid) => {
    stopStream();
    if (!sid || (typeof EventSource === "undefined" && !isNativeClient())) return;
    closeStream = openEventStream({
      url: sessionStreamPath(sid),
      events: ["delta"],
      onEvent: (_type, data) => (live.value = appendTail(live.value, (data as { text?: string }).text ?? "")),
      onState: () => {},
    });
  },
  { immediate: true },
);
onBeforeUnmount(stopStream);

// Transcript modal & branch copy.
const transcriptOpen = ref(false);
const copied = ref(false);
function copyBranch(branch: string) {
  navigator.clipboard?.writeText(branch).catch(() => {});
  copied.value = true;
  setTimeout(() => (copied.value = false), 1500);
}

// Usage calculations.
const usage = computed(() => {
  const u = run.value?.usage;
  return {
    turns: u?.turns ?? 0,
    input_tokens: u?.input_tokens ?? 0,
    output_tokens: u?.output_tokens ?? 0,
    cache_read_tokens: u?.cache_read_tokens ?? 0,
    cache_write_tokens: u?.cache_write_tokens ?? 0,
    cost_usd: u?.cost_usd ?? 0,
  };
});
const cachePct = computed(() => cacheHitPercent(usage.value));
const commits = computed(() => Object.entries(run.value?.result?.commits ?? {}));

// Message composer.
const text = ref("");
const box = ref<HTMLTextAreaElement | null>(null);
onMounted(() => props.focusMessage && setTimeout(() => box.value?.focus(), 60));
const send = useAction((content: string) => threadActions.messageAgent(props.tid, props.handle, content), {
  invalidate: () => [
    keys.agents(props.tid),
    keys.agent(props.tid, props.handle),
    ...(props.pid ? [keys.office(props.pid), keys.projectAllAgents(props.pid)] : []),
  ],
  success: () => $t("已发给 {name}", { name: props.handle }),
  onSuccess: () => (text.value = ""),
});
const submit = () => text.value.trim() && !send.isPending.value && send.mutate(text.value.trim());

const TABS = computed<{ id: RunDrawerTab; label: string; count?: number }[]>(() => [
  { id: "timeline", label: $t("时间线") },
  { id: "files", label: $t("代码与产物"), count: changedFiles.value.length + runDeliverables.value.length || undefined },
  { id: "usage", label: $t("用量") },
  { id: "history", label: $t("同岗位历史") },
]);
</script>

<template>
  <Loading v-if="!run" class="py-10" />
  <div v-else class="flex min-h-0 flex-1 flex-col text-[13px]" data-agent-output>
    <!-- Top metadata summary bar -->
    <div class="flex shrink-0 flex-col gap-2 border-b bg-panel px-4 pb-3 pt-1">
      <div class="flex flex-wrap items-center justify-between gap-2">
        <div class="flex flex-wrap items-center gap-1.5 text-xs text-muted-foreground">
          <span class="rounded-full px-2 py-0.5 text-[11px] font-medium" :class="look?.badgeClass">{{ look?.label }}</span>
          <span v-if="run.merged" class="inline-flex items-center gap-0.5 rounded-full bg-[#2E7D4F]/12 px-2 py-0.5 text-[11px] font-medium text-[#2E7D4F] dark:text-[#5FD08A]">
            <GitMerge class="size-3" />{{ $t("已合并") }}
          </span>
          <span v-if="timeoutWarn" class="inline-flex items-center gap-1 rounded-full bg-destructive/12 px-2 py-0.5 text-[11px] font-medium text-destructive">
            <span class="size-1.5 rounded-full bg-current" aria-hidden="true" />
            {{ $t("超时预警") }} · {{ timeoutGraceText(run, now) }}
          </span>
        </div>
        <div class="flex flex-wrap items-center gap-1.5">
          <button type="button" class="inline-flex h-7 items-center gap-1 rounded-md border bg-panel px-2 text-xs hover:bg-raised" data-open-transcript @click="transcriptOpen = true">
            {{ $t("会话全文") }} <ExternalLink class="size-3" />
          </button>
          <RouterLink
            v-if="showThreadLink && pid && resolvedThreadNo"
            :to="`/projects/${pid}/threads/${resolvedThreadNo}`"
            class="inline-flex h-7 items-center gap-0.5 rounded-md border bg-panel px-2 text-xs hover:bg-raised"
            @click="emit('close')"
          >
            {{ $t("去讨论串 #{no}", { no: resolvedThreadNo }) }} <ArrowUpRight class="size-3.5" />
          </RouterLink>
          <button
            v-if="runActive(run)"
            type="button"
            class="h-7 rounded-md border border-destructive/30 bg-panel px-2 text-xs text-destructive hover:bg-destructive/10"
            data-drawer-cancel
            @click="emit('cancel', run)"
          >
            {{ $t("取消") }}
          </button>
        </div>
      </div>

      <div class="flex flex-wrap items-center gap-x-1.5 gap-y-0.5 text-xs text-muted-foreground">
        <button type="button" class="underline decoration-dotted hover:text-foreground" @click="tab = 'history'">{{ defLine(run) }}</button>
        <span v-if="run.node_name">· <code class="font-mono">{{ run.node_name }}</code></span>
        <span v-if="runTimeLabel(run, now)">· {{ runTimeLabel(run, now) }}</span>
        <span v-if="run.read_only">· {{ $t("只读") }}</span>
      </div>
    </div>

    <!-- 4 Sub-tabs -->
    <div role="tablist" :aria-label="$t('子代理详情页签')" class="flex shrink-0 gap-1 overflow-x-auto border-b bg-sidebar px-4">
      <button
        v-for="t in TABS"
        :key="t.id"
        type="button"
        role="tab"
        :aria-selected="tab === t.id"
        :data-drawer-tab="t.id"
        :class="
          cn(
            'inline-flex h-9 shrink-0 items-center gap-1.5 border-b-2 px-2.5 text-xs transition-colors',
            tab === t.id ? 'border-brand font-semibold text-foreground' : 'border-transparent text-muted-foreground hover:text-foreground',
          )
        "
        @click="tab = t.id"
      >
        <span>{{ t.label }}</span>
        <span v-if="t.count" class="rounded-full bg-raised px-1.5 py-px text-[10px]">{{ t.count }}</span>
      </button>
    </div>

    <!-- Scrollable tab content -->
    <div class="scroll-thin flex min-h-0 flex-1 flex-col gap-4 overflow-y-auto overflow-x-hidden overscroll-y-contain p-4">
      <!-- TAB 1: TIMELINE -->
      <template v-if="tab === 'timeline'">
        <div v-if="openQuestion && pid" class="rounded-xl border border-[hsl(var(--warn)/0.45)] bg-background p-3">
          <WaitingCard :cid="openQuestion.conversation_id || tid" :pid="pid" :question="openQuestion" />
        </div>

        <section v-if="run.status === 'queued' && run.queue_reason" class="flex flex-col gap-1">
          <span class="text-xs font-medium text-muted-foreground">{{ $t("排队原因") }}</span>
          <div class="at-wrap rounded-lg bg-[hsl(var(--warn)/0.12)] px-3 py-2 text-xs text-[hsl(var(--warn))]">{{ run.queue_reason }}</div>
        </section>

        <section v-if="runActive(run) && run.progress" class="flex flex-col gap-1">
          <span class="text-xs font-medium text-muted-foreground">{{ $t("当前步骤") }}</span>
          <div class="at-wrap rounded-lg bg-raised px-3 py-2 text-xs text-foreground">{{ run.progress }}</div>
        </section>

        <Disclosure :summary="$t('指令')">
          <p class="at-wrap whitespace-pre-wrap text-xs leading-relaxed">{{ run.instruction }}</p>
          <div
            v-if="run.inputs?.files?.length || run.inputs?.deliverables?.length || run.inputs?.from_agents?.length"
            class="mt-2 flex flex-wrap gap-1.5 border-t border-dashed pt-2 font-mono text-[11px] text-muted-foreground"
          >
            <span v-for="f in run.inputs.files ?? []" :key="`f-${f}`" class="rounded bg-raised px-1.5 py-0.5">{{ f }}</span>
            <span v-for="d in run.inputs.deliverables ?? []" :key="`d-${d}`" class="rounded bg-raised px-1.5 py-0.5">{{ d }}</span>
            <span v-for="a in run.inputs.from_agents ?? []" :key="`a-${a}`" class="rounded bg-raised px-1.5 py-0.5">← {{ a }}</span>
          </div>
        </Disclosure>

        <section v-if="run.result?.summary || run.error_kind || run.result?.checks?.length" class="flex flex-col gap-1.5">
          <span class="text-xs font-medium text-muted-foreground">{{ $t("结果") }}</span>
          <div
            :class="
              cn(
                'flex flex-col gap-1.5 rounded-lg p-3 text-xs',
                run.status === 'completed' ? 'bg-[#2E7D4F]/10' : run.error_kind ? 'bg-destructive/10' : 'bg-raised',
              )
            "
          >
            <span v-if="run.error_kind" class="font-medium text-destructive">{{ errorKindLabel(run.error_kind) }}</span>
            <p v-if="run.result?.summary" class="at-wrap m-0 whitespace-pre-wrap leading-relaxed">{{ run.result.summary }}</p>
            <ul v-if="run.result?.checks?.length" class="flex flex-col gap-0.5 pt-1 text-xs">
              <li v-for="c in run.result.checks" :key="c.command" :class="c.ok ? 'text-[#2E7D4F] dark:text-[#5FD08A]' : 'text-destructive'">
                {{ c.ok ? "✓" : "✗" }} <code class="font-mono">{{ c.command }}</code>
              </li>
            </ul>
          </div>
        </section>

        <section class="flex flex-col gap-2">
          <span class="text-xs font-medium text-muted-foreground">{{ $t("执行时间线 ({n})", { n: timelineEntries.length }) }}</span>
          <div v-if="timelineEntries.length" class="flex flex-col pl-1" data-run-timeline>
            <div
              v-for="(ev, idx) in timelineEntries"
              :key="ev.key"
              class="relative flex gap-2.5 pb-3 last:pb-0"
            >
              <span
                v-if="idx < timelineEntries.length - 1"
                class="absolute bottom-0 left-[4.5px] top-3.5 w-[1.5px] bg-border"
                aria-hidden="true"
              />
              <span :class="cn('z-[1] mt-1 size-2.5 shrink-0 rounded-full ring-2 ring-panel', DOT_TONE[ev.tone])" />
              <div class="min-w-0 flex-1 text-xs">
                <div class="flex flex-wrap items-center gap-1.5">
                  <span v-if="ev.time" class="font-mono text-[11px] text-muted-foreground">{{ ev.time }}</span>
                  <button
                    v-if="ev.foldedTools?.length"
                    type="button"
                    class="inline-flex items-center gap-1 font-medium text-foreground hover:text-brand"
                    @click="toggleGroup(ev.key)"
                  >
                    <ChevronDown v-if="expandedGroups.has(ev.key)" class="size-3.5" />
                    <ChevronRight v-else class="size-3.5" />
                    <span>{{ ev.title }}</span>
                  </button>
                  <strong v-else class="font-medium text-foreground">{{ ev.title }}</strong>
                </div>
                <p v-if="ev.detail && !expandedGroups.has(ev.key)" class="at-wrap m-0 mt-0.5 text-muted-foreground">{{ ev.detail }}</p>
                <ul v-if="ev.foldedTools?.length && expandedGroups.has(ev.key)" class="mt-1.5 flex flex-col gap-1 rounded-md bg-raised p-2 font-mono text-[11px] text-muted-foreground">
                  <li v-for="(sub, sIdx) in ev.foldedTools" :key="sIdx" class="at-wrap">{{ sub.text }}</li>
                </ul>
              </div>
            </div>
          </div>
          <span v-else class="text-xs text-muted-foreground">{{ $t("暂无时间线事件") }}</span>
        </section>

        <section class="flex min-h-0 flex-col gap-1.5">
          <div class="flex items-center justify-between gap-2">
            <span class="flex items-center gap-1.5 text-xs font-medium text-muted-foreground">
              {{ $t("输出") }}
              <span v-if="runBusy(run)" class="rounded-full bg-[#2E7D4F]/12 px-1.5 py-px text-[10px] font-semibold text-[#2E7D4F] dark:text-[#5FD08A]">● LIVE</span>
            </span>
            <button type="button" class="text-xs text-brand hover:underline" @click="transcriptOpen = true">{{ $t("打开会话全文 ↗") }}</button>
          </div>
          <pre
            v-if="live"
            class="scroll-thin m-0 max-h-[240px] overflow-auto whitespace-pre-wrap rounded-lg bg-[#171922] p-3 font-mono text-[11.5px] leading-relaxed text-[#E5E2DA]"
            data-output-tail
          >{{ live }}</pre>
          <span v-else class="text-xs text-muted-foreground">{{ $t("还没有输出") }}</span>
        </section>
      </template>

      <!-- TAB 2: FILES & DELIVERABLES -->
      <template v-else-if="tab === 'files'">
        <section class="flex flex-col gap-1.5">
          <span class="text-xs font-medium text-muted-foreground">{{ $t("分支与合并状态") }}</span>
          <div class="flex flex-col gap-2 rounded-xl border bg-background p-3.5 text-xs">
            <span v-if="run.read_only" class="text-muted-foreground">{{ $t("此子代理为只读模式，不创建代码分支。") }}</span>
            <template v-else>
              <div class="flex flex-wrap items-center justify-between gap-2">
                <span class="inline-flex items-center gap-1.5 font-mono font-semibold text-foreground">
                  <GitBranch class="size-3.5 text-brand" />{{ run.branch || "—" }}
                </span>
                <button
                  v-if="run.branch"
                  type="button"
                  class="inline-flex h-6 items-center gap-1 rounded border bg-panel px-2 text-[11px] hover:bg-raised"
                  @click="copyBranch(run.branch)"
                >
                  <Check v-if="copied" class="size-3 text-[#2E7D4F]" />
                  <Copy v-else class="size-3" />
                  {{ copied ? $t("已复制") : $t("复制分支名") }}
                </button>
              </div>
              <div class="flex flex-wrap items-center gap-x-3 gap-y-1 text-muted-foreground">
                <span v-if="filesQuery.data.value?.base">{{ $t("基准分支") }}：<code class="font-mono text-foreground">{{ filesQuery.data.value.base }}</code></span>
                <span>
                  {{ $t("合并状态") }}：
                  <strong v-if="run.merged" class="text-[#2E7D4F] dark:text-[#5FD08A]">{{ $t("已合并入讨论串分支") }}</strong>
                  <span v-else>{{ $t("未合并") }}</span>
                </span>
              </div>
              <div v-if="commits.length" class="flex flex-wrap gap-1.5 pt-0.5 font-mono text-[11px]">
                <span v-for="[repo, sha] in commits" :key="repo" class="rounded bg-raised px-2 py-0.5">{{ repo }} @ {{ String(sha).slice(0, 8) }}</span>
              </div>
            </template>
          </div>
        </section>

        <section class="flex flex-col gap-1.5">
          <div class="flex items-center justify-between">
            <span class="text-xs font-medium text-muted-foreground">{{ $t("改动文件 ({n})", { n: changedFiles.length }) }}</span>
            <span v-if="changedFiles.length" class="font-mono text-xs">
              <span class="text-[#2E7D4F] dark:text-[#5FD08A]">+{{ fileTotals.add }}</span>
              <span class="ml-1.5 text-destructive">-{{ fileTotals.del }}</span>
            </span>
          </div>
          <Loading v-if="filesQuery.isLoading.value" class="py-4" />
          <div v-else-if="changedFiles.length" class="overflow-hidden rounded-xl border bg-panel">
            <div
              v-for="f in changedFiles"
              :key="f.filename"
              class="flex items-center justify-between gap-3 border-b px-3 py-2 font-mono text-xs last:border-b-0"
            >
              <span class="at-wrap min-w-0 flex-1">
                <strong
                  :class="
                    cn(
                      'mr-2 uppercase',
                      f.status.startsWith('a') || f.status === 'A'
                        ? 'text-[#2E7D4F] dark:text-[#5FD08A]'
                        : f.status.startsWith('d') || f.status === 'D'
                          ? 'text-destructive'
                          : 'text-[#2F6FDB] dark:text-[#7AA8FF]',
                    )
                  "
                >{{ f.status.slice(0, 1).toUpperCase() }}</strong>{{ f.filename }}
              </span>
              <span class="shrink-0">
                <span class="text-[#2E7D4F] dark:text-[#5FD08A]">+{{ f.additions }}</span>
                <span class="ml-1 text-destructive">-{{ f.deletions }}</span>
              </span>
            </div>
            <div v-if="filesQuery.data.value?.truncated" class="bg-raised px-3 py-1.5 text-[11px] text-muted-foreground">
              {{ $t("文件过多，已截断显示前 200 项") }}
            </div>
          </div>
          <span v-else class="text-xs text-muted-foreground">{{ $t("暂无文件改动记录") }}</span>
        </section>

        <section class="flex flex-col gap-1.5">
          <span class="text-xs font-medium text-muted-foreground">{{ $t("发布的交付物 ({n})", { n: runDeliverables.length }) }}</span>
          <div v-if="runDeliverables.length && pid" class="flex flex-col gap-2">
            <RouterLink
              v-for="d in runDeliverables"
              :key="d.id"
              :to="`/projects/${pid}/deliverables/${d.id}`"
              class="flex items-center justify-between gap-3 rounded-xl border bg-panel p-3 hover:bg-raised/50"
              @click="emit('close')"
            >
              <div class="min-w-0 flex-1">
                <div class="flex items-center gap-1.5 truncate font-medium">
                  <FileCode2 class="size-4 shrink-0 text-brand" />
                  <span class="truncate">{{ d.title }}</span>
                </div>
                <span class="font-mono text-[11px] text-muted-foreground">{{ d.id }} · {{ d.kind }}</span>
              </div>
              <ArrowUpRight class="size-4 shrink-0 text-muted-foreground" />
            </RouterLink>
          </div>
          <span v-else class="text-xs text-muted-foreground">{{ $t("未发布独立交付物") }}</span>
        </section>
      </template>

      <!-- TAB 3: USAGE & ENVIRONMENT -->
      <template v-else-if="tab === 'usage'">
        <div class="grid grid-cols-2 gap-2.5">
          <StatCard :label="$t('预估费用')" :value="`$${usage.cost_usd.toFixed(2)}`" />
          <StatCard :label="$t('缓存命中率')" :value="`${cachePct}%`" />
        </div>

        <section class="flex flex-col gap-1.5">
          <span class="text-xs font-medium text-muted-foreground">{{ $t("Token 与回合明细") }}</span>
          <div class="overflow-hidden rounded-xl border bg-panel text-xs">
            <div class="flex justify-between border-b px-3.5 py-2.5">
              <span class="text-muted-foreground">{{ $t("执行回合数") }}</span>
              <strong class="font-mono">{{ usage.turns }}</strong>
            </div>
            <div class="flex justify-between border-b px-3.5 py-2.5">
              <span class="text-muted-foreground">{{ $t("输入 Tokens") }}</span>
              <strong class="font-mono">{{ usage.input_tokens.toLocaleString() }}</strong>
            </div>
            <div class="flex justify-between border-b px-3.5 py-2.5">
              <span class="text-muted-foreground">{{ $t("输出 Tokens") }}</span>
              <strong class="font-mono">{{ usage.output_tokens.toLocaleString() }}</strong>
            </div>
            <div class="flex justify-between border-b px-3.5 py-2.5">
              <span class="text-muted-foreground">{{ $t("缓存读取 Tokens") }}</span>
              <strong class="font-mono">{{ usage.cache_read_tokens.toLocaleString() }}</strong>
            </div>
            <div class="flex justify-between px-3.5 py-2.5">
              <span class="text-muted-foreground">{{ $t("缓存写入 Tokens") }}</span>
              <strong class="font-mono">{{ usage.cache_write_tokens.toLocaleString() }}</strong>
            </div>
          </div>
        </section>

        <section class="flex flex-col gap-1.5">
          <span class="text-xs font-medium text-muted-foreground">{{ $t("运行环境与调度配置") }}</span>
          <div class="overflow-hidden rounded-xl border bg-panel text-xs">
            <div class="flex justify-between gap-3 border-b px-3.5 py-2.5">
              <span class="text-muted-foreground">{{ $t("岗位定义") }}</span>
              <span class="font-mono">{{ run.def_kind }} / {{ run.def_name }}</span>
            </div>
            <div class="flex justify-between gap-3 border-b px-3.5 py-2.5">
              <span class="text-muted-foreground">{{ $t("Runtime 与模型") }}</span>
              <span class="truncate font-mono">{{ defLine(run) }}</span>
            </div>
            <div class="flex justify-between gap-3 border-b px-3.5 py-2.5">
              <span class="text-muted-foreground">{{ $t("节点与会话") }}</span>
              <span class="truncate font-mono">{{ run.node_name || $t("待分配") }}<template v-if="run.session_id"> ({{ run.session_id }})</template></span>
            </div>
            <div class="flex justify-between gap-3 border-b px-3.5 py-2.5">
              <span class="text-muted-foreground">{{ $t("超时限制") }}</span>
              <span>{{ $t("{n} 分钟", { n: run.timeout_min }) }}</span>
            </div>
            <div class="flex justify-between gap-3 px-3.5 py-2.5">
              <span class="text-muted-foreground">{{ $t("中断恢复次数") }}</span>
              <span class="font-mono">{{ run.attempts }} / 1</span>
            </div>
          </div>
        </section>
      </template>

      <!-- TAB 4: SAME ROLE HISTORY -->
      <template v-else-if="tab === 'history'">
        <div class="flex flex-wrap items-center justify-between gap-2">
          <span class="text-xs text-muted-foreground">{{ $t("岗位「{role}」的历史子代理记录", { role: run.def_name }) }}</span>
          <div v-if="pid" class="flex flex-wrap gap-1.5">
            <select v-model="histThread" :aria-label="$t('按讨论串筛选')" class="h-7 rounded-md border border-input bg-panel px-2 text-xs">
              <option value="all">{{ $t("全部讨论串") }}</option>
              <option v-for="th in projectThreads.data.value ?? []" :key="th.id" :value="String(th.no)">#{{ th.no }}</option>
            </select>
            <select v-model="histStatus" :aria-label="$t('按状态筛选')" class="h-7 rounded-md border border-input bg-panel px-2 text-xs">
              <option value="all">{{ $t("全部状态") }}</option>
              <option value="active">{{ $t("运行中 / 排队") }}</option>
              <option value="completed">{{ $t("已完成") }}</option>
              <option value="bad">{{ $t("失败 / 超时 / 取消") }}</option>
            </select>
          </div>
        </div>

        <Loading v-if="projectHist.isLoading.value || localAgents.isLoading.value" class="py-6" />
        <div v-else-if="historyRuns.length" class="overflow-hidden rounded-xl border bg-panel">
          <button
            v-for="item in historyRuns"
            :key="item.id"
            type="button"
            :class="
              cn(
                'flex w-full flex-col gap-1 border-b px-3.5 py-2.5 text-left text-xs transition-colors last:border-b-0 hover:bg-raised/60',
                item.id === run.id && 'bg-brand/10',
              )
            "
            @click="emit('selectRun', { tid: item.thread_id || tid, handle: item.handle, title: item.title, threadNo: item.thread_no ?? resolvedThreadNo })"
          >
            <div class="flex items-center gap-2">
              <span class="font-mono font-semibold">
                <template v-if="item.thread_no">#{{ item.thread_no }} / </template>{{ item.handle }}
              </span>
              <span v-if="item.id === run.id" class="rounded-full bg-brand/15 px-1.5 py-px text-[10px] font-medium text-brand">{{ $t("当前") }}</span>
              <span class="min-w-0 flex-1 truncate font-medium">{{ item.title }}</span>
              <span class="rounded-full px-1.5 py-px text-[10px]" :class="runLook(item.status).badgeClass">{{ runLook(item.status).label }}</span>
            </div>
            <div class="flex flex-wrap gap-x-2 text-[11px] text-muted-foreground">
              <span>{{ item.node_name || $t("待分配") }}</span>
              <span v-if="runTimeLabel(item, now)">· {{ runTimeLabel(item, now) }}</span>
              <span v-if="item.usage?.cost_usd">· ${{ item.usage.cost_usd.toFixed(2) }}</span>
            </div>
          </button>
        </div>
        <p v-else class="py-6 text-center text-xs text-muted-foreground">{{ $t("暂无同岗位记录") }}</p>

        <button
          v-if="pid && projectHist.hasNextPage.value"
          type="button"
          class="h-8 self-center rounded-lg border bg-panel px-4 text-xs hover:bg-raised"
          :disabled="projectHist.isFetchingNextPage.value"
          @click="projectHist.fetchNextPage()"
        >
          {{ projectHist.isFetchingNextPage.value ? $t("加载中…") : $t("加载更多") }}
        </button>
      </template>
    </div>

    <!-- Bottom sticky composer -->
    <form v-if="runMessageable(run)" class="flex shrink-0 items-end gap-2 border-t bg-panel px-4 py-3" @submit.prevent="submit">
      <textarea
        ref="box"
        v-model="text"
        rows="2"
        maxlength="50000"
        :aria-label="$t('发给 {name}', { name: run.handle })"
        :placeholder="
          run.status === 'completed'
            ? $t('发给 {name}（组长会收到抄送；发送后自动重开返工）', { name: run.handle })
            : $t('发给 {name}（组长会收到抄送）', { name: run.handle })
        "
        class="min-h-[42px] flex-1 resize-none rounded-lg border border-input bg-background px-2.5 py-1.5 text-[13px] outline-none focus:border-foreground/50"
        @keydown.enter.exact.prevent="submit"
      />
      <el-button type="primary" native-type="submit" :disabled="!text.trim()" :loading="send.isPending.value">{{ $t("发送") }}</el-button>
    </form>
    <div v-else class="shrink-0 border-t bg-panel px-4 py-2.5 text-xs text-muted-foreground">
      {{ $t("此子代理已结束（{state}），无法继续发消息。", { state: look?.label ?? run.status }) }}
    </div>

    <AgentTranscriptDialog v-model:open="transcriptOpen" :run="run" :thread-no="resolvedThreadNo" :live-tail="live" :activities="lines" />
  </div>
</template>
