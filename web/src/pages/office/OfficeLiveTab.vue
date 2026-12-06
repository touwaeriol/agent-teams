<script setup lang="ts">
// Office Tab 1: 总览 (Live Overview)
// - Thread scope filter chips + search input
// - Top "等你处理" attention queue
// - Unified Pixel Office (collapsible)
// - Middle "正在运行与排队" flat list sorted by attention -> running -> queued and timestamp
// - Bottom "最近结束" flat list (last 24h runs)
import { $t } from "@/i18n";
import { Search } from "lucide-vue-next";
import { computed, ref } from "vue";
import type {
  AgentRunView,
  NodeBrief,
  OfficeEmployeeView,
  QuestionView,
  RoleView,
  ThreadView,
} from "@/api/views";
import AgentCard from "@/components/app/agents/AgentCard.vue";
import { runActive } from "@/components/app/agents/agents";
import { cn } from "@/lib/utils";
import AttentionSection from "./AttentionSection.vue";
import PixelWorkspace from "./PixelWorkspace.vue";
import {
  buildAttentionItems,
  filterRecentDoneRuns,
  isScopeThread,
  listActiveOfficeRuns,
  questionForRun,
  roleColorOf,
  roleTitleMap,
  threadTitleMap,
  type DoneRunFilter,
} from "./logic";

const props = defineProps<{
  pid: string;
  threads: ThreadView[];
  runs: AgentRunView[];
  employees: OfficeEmployeeView[];
  nodes: NodeBrief[];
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
const doneFilter = ref<DoneRunFilter>("all");

const roleTitles = computed(() => roleTitleMap(props.roles ?? []));
const threadTitles = computed(() => threadTitleMap(props.threads));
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

const activeRuns = computed(() =>
  listActiveOfficeRuns({
    runs: props.runs,
    questions: props.questions,
    now: props.now,
    focusThread: props.focusThread,
    query: searchQuery.value,
    roleTitles: roleTitles.value,
    threadTitles: threadTitles.value,
  }),
);

const doneRuns = computed(() =>
  filterRecentDoneRuns(props.runs, doneFilter.value, {
    focusThread: props.focusThread,
    query: searchQuery.value,
    roleTitles: roleTitles.value,
    threadTitles: threadTitles.value,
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

    <!-- Unified Lightweight Pixel Office -->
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

    <!-- Middle: Flat Active & Queued Runs -->
    <section class="flex flex-col gap-2.5" :aria-label="$t('正在运行与排队')">
      <div class="flex flex-wrap items-center gap-2">
        <h2 class="m-0 text-[15px] font-semibold">{{ $t("正在运行与排队 ({n})", { n: activeRuns.length }) }}</h2>
        <span class="text-xs text-muted-foreground">{{ $t("点击子代理卡片查看时间线、改动文件、用量或直接发消息") }}</span>
      </div>

      <div v-if="activeRuns.length === 0" class="rounded-xl border border-dashed bg-panel px-4 py-8 text-center text-[13px] text-muted-foreground">
        {{ $t("当前筛选条件下没有运行中或排队的子代理") }}
      </div>
      <div v-else class="flex flex-col gap-2">
        <AgentCard
          v-for="r in activeRuns"
          :key="r.id"
          :run="r"
          :now="now"
          :pid="pid"
          show-thread
          :thread-title="threadTitles.get(r.thread_no)"
          :selected="selectedRunId === r.id"
          :role-title="roleTitles.get(r.def_name)"
          :role-color="roleColorOf(r.def_name, roles)"
          :waiting-question="questionForRun(questions, r.thread_no, r.handle)"
          @output="emit('openRun', r)"
          @message="emit('openRun', r, true)"
          @cancel="emit('cancelRun', r)"
        />
      </div>
    </section>

    <!-- Bottom: Recent 24h Finished Runs (Flat) -->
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
          :pid="pid"
          show-thread
          :thread-title="threadTitles.get(r.thread_no)"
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
