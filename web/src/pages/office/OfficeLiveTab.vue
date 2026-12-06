<script setup lang="ts">
// Office Tab 1: 总览 (Live Overview)
// - Thread scope filter chips + search input
// - Lightweight Pixel Workspace (collapsible)
// - Top "等你处理" attention queue
// - Middle "正在运行与排队" grouped by active thread (lead status + run cards) or flat
// - Bottom "最近结束" (last 24h runs)
import { $t } from "@/i18n";
import { ArrowRight, GitBranch, Search } from "lucide-vue-next";
import { computed, ref } from "vue";
import { RouterLink } from "vue-router";
import type {
  AgentRunView,
  CheckView,
  NodeBrief,
  OfficeEmployeeView,
  QuestionView,
  RoleView,
  ThreadView,
} from "@/api/views";
import AgentCard from "@/components/app/agents/AgentCard.vue";
import { runActive, sortRuns } from "@/components/app/agents/agents";
import LiveDot from "@/components/app/LiveDot.vue";
import { cn } from "@/lib/utils";
import AttentionSection from "./AttentionSection.vue";
import PixelWorkspace from "./PixelWorkspace.vue";
import {
  buildAttentionItems,
  filterRecentDoneRuns,
  groupActiveRunsByThread,
  isScopeThread,
  matchesRunFilter,
  questionForRun,
  roleColorOf,
  roleTitleMap,
  type ActiveLayoutMode,
  type DoneRunFilter,
} from "./logic";

const props = defineProps<{
  pid: string;
  threads: ThreadView[];
  runs: AgentRunView[];
  employees: OfficeEmployeeView[];
  nodes: NodeBrief[];
  ci: Record<string, CheckView[] | null>;
  roles?: RoleView[];
  questions: QuestionView[];
  focusThread: number | null;
  selectedRunId: string | null;
  now: number;
}>();

const emit = defineEmits<{
  "update:focusThread": [no: number | null];
  openRun: [run: AgentRunView, message?: boolean];
  cancelRun: [run: AgentRunView];
  openLead: [threadNo: number];
}>();

const searchQuery = ref("");
const layoutMode = ref<ActiveLayoutMode>("grouped");
const doneFilter = ref<DoneRunFilter>("all");

const roleTitles = computed(() => roleTitleMap(props.roles ?? []));
const scopeThreads = computed(() => props.threads.filter(isScopeThread).sort((a, b) => b.no - a.no));

function activeCountOfThread(no: number): number {
  return props.runs.filter((r) => r.thread_no === no && runActive(r)).length;
}

const attentionItems = computed(() =>
  buildAttentionItems({
    threads: props.threads,
    runs: props.runs,
    questions: props.questions,
    focusThread: props.focusThread,
    now: props.now,
  }),
);

const activeRunsFiltered = computed(() =>
  sortRuns(
    props.runs.filter(
      (r) => runActive(r) && matchesRunFilter(r, { focusThread: props.focusThread, query: searchQuery.value, roleTitles: roleTitles.value }),
    ),
  ),
);

const threadGroups = computed(() =>
  groupActiveRunsByThread({
    threads: props.threads,
    runs: props.runs,
    employees: props.employees,
    ci: props.ci,
    focusThread: props.focusThread,
    query: searchQuery.value,
    roleTitles: roleTitles.value,
  }),
);

const doneRuns = computed(() =>
  filterRecentDoneRuns(props.runs, doneFilter.value, {
    focusThread: props.focusThread,
    query: searchQuery.value,
    roleTitles: roleTitles.value,
  }),
);
</script>

<template>
  <div class="flex flex-col gap-4">
    <!-- Scope chips + Search input -->
    <div class="flex flex-wrap items-center justify-between gap-2.5">
      <div role="group" :aria-label="$t('讨论串范围')" class="flex flex-wrap items-center gap-1.5">
        <button
          type="button"
          :class="
            cn(
              'h-8 rounded-lg border px-3 text-xs font-medium transition-colors',
              focusThread === null ? 'border-primary bg-primary text-primary-foreground' : 'bg-panel text-muted-foreground hover:text-foreground',
            )
          "
          @click="emit('update:focusThread', null)"
        >
          {{ $t("全部讨论串") }}
        </button>
        <button
          v-for="t in scopeThreads"
          :key="t.id"
          type="button"
          :class="
            cn(
              'inline-flex h-8 items-center gap-1.5 rounded-lg border px-2.5 text-xs transition-colors',
              focusThread === t.no ? 'border-primary bg-primary font-medium text-primary-foreground' : 'bg-panel text-muted-foreground hover:text-foreground',
            )
          "
          @click="emit('update:focusThread', focusThread === t.no ? null : t.no)"
        >
          <span class="font-mono font-semibold">#{{ t.no }}</span>
          <span class="text-[11px] opacity-85">
            {{ t.status === "review" ? $t("待验收") : $t("{n} 在跑", { n: activeCountOfThread(t.no) }) }}
          </span>
        </button>
      </div>

      <div class="relative flex min-w-[210px] flex-1 sm:max-w-[260px]">
        <Search class="pointer-events-none absolute left-2.5 top-1/2 size-3.5 -translate-y-1/2 text-muted-foreground" />
        <input
          v-model="searchQuery"
          type="search"
          :placeholder="$t('搜索 aN、标题、岗位、节点…')"
          class="h-8 w-full rounded-lg border border-input bg-panel pl-8 pr-2.5 text-xs outline-none focus:border-foreground/50"
        />
      </div>
    </div>

    <!-- Top: Waiting on User / Attention Queue (highest priority on desktop & mobile) -->
    <AttentionSection
      :pid="pid"
      :items="attentionItems"
      :now="now"
      @open-run="(r, msg) => emit('openRun', r, msg)"
      @cancel-run="(r) => emit('cancelRun', r)"
    />

    <!-- Lightweight Pixel Workspace -->
    <PixelWorkspace
      :pid="pid"
      :threads="threads"
      :runs="runs"
      :employees="employees"
      :nodes="nodes"
      :roles="roles"
      :questions="questions"
      :focus-thread="focusThread"
      :selected-run-id="selectedRunId"
      :now="now"
      @focus-thread="(no) => emit('update:focusThread', no)"
      @open-run="(r) => emit('openRun', r)"
      @open-lead="(no) => emit('openLead', no)"
    />

    <!-- Middle: Active & Queued Runs grouped by thread -->
    <section class="flex flex-col gap-2.5" :aria-label="$t('正在运行与排队')">
      <div class="flex flex-wrap items-center justify-between gap-2">
        <div class="flex flex-wrap items-center gap-2">
          <h2 class="m-0 text-[15px] font-semibold">{{ $t("正在运行与排队 ({n})", { n: activeRunsFiltered.length }) }}</h2>
          <span class="text-xs text-muted-foreground">{{ $t("点击子代理卡片查看时间线、改动文件、用量或直接发消息") }}</span>
        </div>
        <div class="inline-flex rounded-lg border bg-raised p-0.5 text-xs">
          <button
            type="button"
            :class="cn('rounded-md px-2.5 py-1 transition-colors', layoutMode === 'grouped' ? 'bg-panel font-semibold text-foreground shadow-sm' : 'text-muted-foreground')"
            @click="layoutMode = 'grouped'"
          >
            {{ $t("按讨论串分组") }}
          </button>
          <button
            type="button"
            :class="cn('rounded-md px-2.5 py-1 transition-colors', layoutMode === 'flat' ? 'bg-panel font-semibold text-foreground shadow-sm' : 'text-muted-foreground')"
            @click="layoutMode = 'flat'"
          >
            {{ $t("平铺列表") }}
          </button>
        </div>
      </div>

      <template v-if="layoutMode === 'grouped'">
        <div v-if="threadGroups.length === 0" class="rounded-xl border border-dashed bg-panel px-4 py-8 text-center text-[13px] text-muted-foreground">
          {{ $t("当前筛选条件下没有活跃的讨论串或运行中的子代理") }}
        </div>
        <div
          v-for="g in threadGroups"
          :key="g.threadNo"
          class="overflow-hidden rounded-xl border bg-panel"
          :data-thread-group="g.threadNo"
        >
          <header class="flex flex-wrap items-center justify-between gap-2 border-b bg-sidebar px-4 py-2.5">
            <div class="flex min-w-0 flex-wrap items-center gap-2">
              <span class="font-mono text-sm font-bold text-brand">#{{ g.threadNo }}</span>
              <span class="truncate text-sm font-semibold">{{ g.title }}</span>
              <button
                type="button"
                class="inline-flex items-center gap-1.5 rounded-md border bg-panel px-2 py-0.5 text-xs text-muted-foreground transition-colors hover:border-brand hover:text-foreground"
                @click="emit('openLead', g.threadNo)"
              >
                <LiveDot color="#C8622A" :on="g.lead.state === 'typing' || g.lead.state === 'running' || g.lead.state === 'thinking'" :size="6" />
                <span class="max-w-[280px] truncate">
                  {{ g.lead.nodeName ? $t("组长 ({node})：{doing}", { node: g.lead.nodeName, doing: g.lead.doing }) : $t("组长：{doing}", { doing: g.lead.doing }) }}
                </span>
              </button>
            </div>

            <div class="flex items-center gap-2">
              <span
                v-if="g.prNumber"
                :class="
                  cn(
                    'rounded-full px-2 py-0.5 font-mono text-[11px] font-medium',
                    g.ci.tone === 'bad'
                      ? 'bg-destructive/12 text-destructive'
                      : 'bg-[#2E7D4F]/12 text-[#2E7D4F] dark:text-[#5FD08A]',
                  )
                "
              >
                PR #{{ g.prNumber }}<template v-if="g.ci.label"> · {{ g.ci.label }}</template>
              </span>
              <span v-else-if="g.branch" class="hidden items-center gap-1 font-mono text-[11px] text-muted-foreground sm:inline-flex">
                <GitBranch class="size-3" />{{ g.branch }}
              </span>
              <RouterLink
                :to="`/projects/${pid}/threads/${g.threadNo}`"
                class="inline-flex h-7 items-center gap-1 rounded-md border bg-panel px-2.5 text-xs font-medium hover:bg-raised"
              >
                {{ $t("进入讨论串") }} <ArrowRight class="size-3" />
              </RouterLink>
            </div>
          </header>

          <div v-if="g.runs.length" class="flex flex-col gap-2 p-3">
            <AgentCard
              v-for="r in g.runs"
              :key="r.id"
              :run="r"
              :now="now"
              :selected="selectedRunId === r.id"
              :role-title="roleTitles.get(r.def_name)"
              :role-color="roleColorOf(r.def_name, roles)"
              :waiting-question="questionForRun(questions, g.threadNo, r.handle)"
              @output="emit('openRun', r)"
              @message="emit('openRun', r, true)"
              @cancel="emit('cancelRun', r)"
            />
          </div>
          <p v-else class="m-0 px-4 py-4 text-xs text-muted-foreground">
            {{ $t("组长正在阅读上下文或规划拆解，暂未在跑子代理") }}
          </p>
        </div>
      </template>

      <template v-else>
        <div v-if="activeRunsFiltered.length === 0" class="rounded-xl border border-dashed bg-panel px-4 py-8 text-center text-[13px] text-muted-foreground">
          {{ $t("当前筛选条件下没有运行中或排队的子代理") }}
        </div>
        <div v-else class="flex flex-col gap-2">
          <AgentCard
            v-for="r in activeRunsFiltered"
            :key="r.id"
            :run="r"
            :now="now"
            show-thread
            :selected="selectedRunId === r.id"
            :role-title="roleTitles.get(r.def_name)"
            :role-color="roleColorOf(r.def_name, roles)"
            :waiting-question="questionForRun(questions, r.thread_no, r.handle)"
            @output="emit('openRun', r)"
            @message="emit('openRun', r, true)"
            @cancel="emit('cancelRun', r)"
          />
        </div>
      </template>
    </section>

    <!-- Bottom: Recent 24h Finished Runs -->
    <section class="flex flex-col gap-2.5 pt-1" :aria-label="$t('最近结束')">
      <div class="flex flex-wrap items-center justify-between gap-2">
        <div class="flex flex-wrap items-center gap-2">
          <h2 class="m-0 text-[15px] font-semibold">{{ $t("最近结束 ({n})", { n: doneRuns.length }) }}</h2>
          <span class="text-xs text-muted-foreground">{{ $t("近 24 小时内完成、失败、超时或取消的子代理") }}</span>
        </div>
        <div class="inline-flex rounded-lg border bg-raised p-0.5 text-xs">
          <button
            type="button"
            :class="cn('rounded-md px-2.5 py-1 transition-colors', doneFilter === 'all' ? 'bg-panel font-semibold text-foreground shadow-sm' : 'text-muted-foreground')"
            @click="doneFilter = 'all'"
          >
            {{ $t("全部") }}
          </button>
          <button
            type="button"
            :class="cn('rounded-md px-2.5 py-1 transition-colors', doneFilter === 'bad' ? 'bg-panel font-semibold text-foreground shadow-sm' : 'text-muted-foreground')"
            @click="doneFilter = 'bad'"
          >
            {{ $t("仅失败 / 超时") }}
          </button>
          <button
            type="button"
            :class="cn('rounded-md px-2.5 py-1 transition-colors', doneFilter === 'merged' ? 'bg-panel font-semibold text-foreground shadow-sm' : 'text-muted-foreground')"
            @click="doneFilter = 'merged'"
          >
            {{ $t("已合并") }}
          </button>
        </div>
      </div>

      <div v-if="doneRuns.length" class="flex flex-col gap-2">
        <AgentCard
          v-for="r in doneRuns"
          :key="r.id"
          :run="r"
          :now="now"
          show-thread
          :selected="selectedRunId === r.id"
          :role-title="roleTitles.get(r.def_name)"
          :role-color="roleColorOf(r.def_name, roles)"
          @output="emit('openRun', r)"
          @message="emit('openRun', r, true)"
          @cancel="emit('cancelRun', r)"
        />
      </div>
      <div v-else class="rounded-xl border border-dashed bg-panel px-4 py-6 text-center text-xs text-muted-foreground">
        {{ $t("近 24 小时暂无匹配的结束记录") }}
      </div>
    </section>
  </div>
</template>
