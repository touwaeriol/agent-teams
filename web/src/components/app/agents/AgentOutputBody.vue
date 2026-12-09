<script setup lang="ts">
// Shared 4-tab Run Detail body (used inside AgentOutput drawer on both the thread panel and Office):
// 1. 对话 (the run as a Claude Code style chat: AgentChatStream.vue)
// 2. 代码与产物 (Branch, commits, changed files from /files, deliverables, merge status)
// 3. 用量 (Tokens, cache hit %, cost, runtime/node/timeout metadata)
// 4. 同岗位历史 (Paginated /api/projects/{pid}/agents filtered by def_name, thread & status)
import { $t } from "@/i18n";
import { ArrowUpRight, Check, Copy, FileCode2, GitBranch, GitMerge } from "lucide-vue-next";
import { computed, ref, watch } from "vue";
import { RouterLink } from "vue-router";
import {
  useActorActivity,
  useAgent,
  useAgentFiles,
  useAgents,
  useProjectAgents,
  useThreadDeliverables,
  useThreads,
  useWaiting,
} from "@/api/queries";
import type { QuestionView } from "@/api/views";
import Loading from "@/components/common/Loading.vue";
import StatCard from "@/components/common/StatCard.vue";
import { useNow } from "@/lib/useNow";
import { cn } from "@/lib/utils";
import AgentChatStream from "./AgentChatStream.vue";
import AgentComposer from "./AgentComposer.vue";
import {
  cacheHitPercent,
  defLine,
  isTimeoutWarn,
  runActive,
  runLook,
  runMessageable,
  runTimeLabel,
  sortRuns,
  timeoutGraceText,
  type AgentRun,
  type AgentRunDetail,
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

// Branch copy.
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

const TABS = computed<{ id: RunDrawerTab; label: string; count?: number }[]>(() => [
  { id: "timeline", label: $t("对话") },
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

    <!-- TAB 1: the run as a chat (scrolls on its own, follows the bottom) -->
    <AgentChatStream
      v-if="tab === 'timeline'"
      :run="run"
      :tid="tid"
      :pid="pid"
      :thread-no="resolvedThreadNo"
      :question="openQuestion"
      :activities="lines"
    />

    <!-- Other tabs: one scrollable column -->
    <div v-else class="scroll-thin flex min-h-0 flex-1 flex-col gap-4 overflow-y-auto overflow-x-hidden overscroll-y-contain p-4">
      <!-- TAB 2: FILES & DELIVERABLES -->
      <template v-if="tab === 'files'">
        <section class="flex flex-col gap-1.5">
          <span class="text-xs font-medium text-muted-foreground">{{ $t("分支与合并状态") }}</span>
          <div class="flex flex-col gap-2 rounded-xl border bg-background p-3.5 text-xs">
            <span v-if="run.read_only" class="text-muted-foreground">{{ $t("此子代理没有自己的分支，改动不会推送或合并。") }}</span>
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
    <AgentComposer v-if="runMessageable(run)" :tid="tid" :handle="run.handle" :pid="pid" :reopens="run.status === 'completed'" :focus="focusMessage" />
    <div v-else class="shrink-0 border-t bg-panel px-4 py-2.5 text-xs text-muted-foreground">
      {{ $t("此子代理已结束（{state}），无法继续发消息。", { state: look?.label ?? run.status }) }}
    </div>

  </div>
</template>
