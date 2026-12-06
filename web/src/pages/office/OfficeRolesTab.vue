<script setup lang="ts">
// Office Tab 2: 岗位与历史 Run (Roles & Historical Runs)
// - Role template cards with 7-day stats & active run count
// - Filterable, cursor-paginated project run history (GET /api/projects/{pid}/agents)
import { $t } from "@/i18n";
import { ArrowUpRight } from "lucide-vue-next";
import { computed, ref, watch } from "vue";
import { RouterLink } from "vue-router";
import { useProjectAgents, useProjectAgentStats } from "@/api/queries";
import type { AgentRunView, QuestionView, RoleView, ThreadView } from "@/api/views";
import AgentCard from "@/components/app/agents/AgentCard.vue";
import { formatDurationSeconds, runActive } from "@/components/app/agents/agents";
import Loading from "@/components/common/Loading.vue";
import Panel from "@/components/common/Panel.vue";
import { roleName } from "@/lib/roles";
import { cn } from "@/lib/utils";
import { questionForRun, roleColorOf, roleTitleMap, threadTitleMap } from "./logic";

const props = defineProps<{
  pid: string;
  threads: ThreadView[];
  liveRuns: AgentRunView[];
  roles: RoleView[];
  questions: QuestionView[];
  selectedRunId: string | null;
  initialRole?: string;
  now: number;
}>();

const emit = defineEmits<{
  openRun: [run: AgentRunView, message?: boolean];
  cancelRun: [run: AgentRunView];
}>();

const pickedRole = ref<string>(props.initialRole || "all");
watch(
  () => props.initialRole,
  (v) => {
    if (v) pickedRole.value = v;
  },
);
const threadFilter = ref<string>("all");
const statusFilter = ref<string>("all");

const stats7d = useProjectAgentStats(() => props.pid, 7);
const statsByDef = computed(() => new Map((stats7d.data.value?.by_def ?? []).map((d) => [d.def_name, d])));

const memberRoles = computed(() => {
  const templ = props.roles.filter((r) => r.tier === "member");
  const known = new Set(templ.map((r) => r.role));
  const extras = (stats7d.data.value?.by_def ?? [])
    .filter((d) => !known.has(d.def_name))
    .map((d) => ({ role: d.def_name, title: d.def_name, description: "", look: { color: roleColorOf(d.def_name, props.roles), outfit: "tee", accessory: "none" } }));
  return [
    ...templ.map((r) => ({ role: r.role, title: roleName(r), description: r.description, look: r.look })),
    ...extras,
  ];
});

const roleTitles = computed(() => roleTitleMap(props.roles));
const threadTitles = computed(() => threadTitleMap(props.threads));

function activeForRole(role: string): number {
  return props.liveRuns.filter((r) => r.def_name === role && runActive(r)).length;
}

const statusQuery = computed(() => {
  if (statusFilter.value === "active") return "queued,starting,running,interrupted";
  if (statusFilter.value === "completed") return "completed";
  if (statusFilter.value === "failed") return "failed,timed_out";
  if (statusFilter.value === "cancelled") return "cancelled";
  return undefined;
});

const agentsQuery = useProjectAgents(
  () => props.pid,
  () => ({
    def_name: pickedRole.value !== "all" ? pickedRole.value : undefined,
    thread_no: threadFilter.value !== "all" ? Number(threadFilter.value) : undefined,
    status: statusQuery.value,
    limit: 25,
  }),
);

const historyRuns = computed<AgentRunView[]>(() => (agentsQuery.data.value?.pages ?? []).flatMap((p) => p.runs ?? []));
</script>

<template>
  <div class="flex flex-col gap-4">
    <Panel padding="sm" :label="$t('岗位模板与近 7 天表现')">
      <template #title>{{ $t("岗位模板与调用统计") }}</template>
      <template #description>{{ $t("组长按岗位定义模板按需派生独立子代理，点击岗位卡片筛选下方历史运行记录") }}</template>
      <template #action>
        <RouterLink
          to="/settings/team"
          class="inline-flex h-7 items-center gap-1 rounded-md border bg-panel px-2.5 text-xs font-medium hover:bg-raised"
        >
          {{ $t("管理岗位模板") }} <ArrowUpRight class="size-3.5" />
        </RouterLink>
      </template>

      <div class="grid grid-cols-[repeat(auto-fit,minmax(min(220px,100%),1fr))] gap-2.5">
        <button
          v-for="r in memberRoles"
          :key="r.role"
          type="button"
          :class="
            cn(
              'flex flex-col gap-2 rounded-xl border bg-background p-3 text-left transition-all hover:border-input',
              pickedRole === r.role && 'border-brand ring-2 ring-brand/20',
            )
          "
          :data-role-filter="r.role"
          @click="pickedRole = pickedRole === r.role ? 'all' : r.role"
        >
          <div class="flex items-center justify-between gap-2">
            <span class="flex min-w-0 items-center gap-1.5 text-sm font-semibold">
              <span class="size-2.5 shrink-0 rounded-[2px]" :style="{ background: r.look.color || '#4C7BD0' }" />
              <span class="truncate">{{ r.title }}</span>
              <code class="font-mono text-xs font-normal text-muted-foreground">{{ r.role }}</code>
            </span>
            <span
              v-if="activeForRole(r.role)"
              class="shrink-0 rounded-full bg-[#2F6FDB]/12 px-2 py-0.5 text-[11px] font-medium text-[#2F6FDB] dark:text-[#7AA8FF]"
            >
              {{ $t("{n} 在跑", { n: activeForRole(r.role) }) }}
            </span>
          </div>
          <p v-if="r.description" class="m-0 line-clamp-2 text-xs text-muted-foreground">{{ r.description }}</p>
          <div class="mt-auto flex flex-wrap gap-x-2 gap-y-0.5 border-t pt-2 text-[11px] text-muted-foreground">
            <span>{{ $t("近 7 天 {n} 次", { n: statsByDef.get(r.role)?.total ?? 0 }) }}</span>
            <template v-if="statsByDef.get(r.role)?.total">
              <span>
                · {{ $t("完成率") }}
                <strong class="text-[#2E7D4F] dark:text-[#5FD08A]">
                  {{ Math.round(((statsByDef.get(r.role)!.completed || 0) / statsByDef.get(r.role)!.total) * 100) }}%
                </strong>
              </span>
              <span>· {{ formatDurationSeconds(statsByDef.get(r.role)!.avg_duration_s) }}</span>
              <span v-if="statsByDef.get(r.role)!.cost_usd">· ${{ statsByDef.get(r.role)!.cost_usd.toFixed(2) }}</span>
            </template>
          </div>
        </button>
      </div>
    </Panel>

    <!-- Filtered & paginated run list -->
    <section class="overflow-hidden rounded-xl border bg-panel">
      <header class="flex flex-wrap items-center justify-between gap-2.5 border-b bg-sidebar px-4 py-2.5">
        <div class="flex flex-wrap items-center gap-2">
          <h3 class="m-0 text-sm font-semibold">
            {{
              pickedRole === "all"
                ? $t("全部岗位运行记录")
                : $t("岗位「{role}」运行记录", { role: roleTitles.get(pickedRole) ?? pickedRole })
            }}
          </h3>
          <button
            v-if="pickedRole !== 'all'"
            type="button"
            class="rounded border bg-panel px-2 py-0.5 text-[11px] text-muted-foreground hover:text-foreground"
            @click="pickedRole = 'all'"
          >
            {{ $t("显示全部岗位") }}
          </button>
        </div>

        <div class="flex min-w-0 flex-wrap items-center gap-2">
          <select v-model="pickedRole" :aria-label="$t('按岗位筛选')" class="h-8 max-w-full rounded-lg border border-input bg-panel px-2.5 text-xs">
            <option value="all">{{ $t("全部岗位") }}</option>
            <option v-for="r in memberRoles" :key="r.role" :value="r.role">{{ r.title }} ({{ r.role }})</option>
          </select>

          <select v-model="threadFilter" :aria-label="$t('按讨论串筛选')" class="h-8 max-w-full rounded-lg border border-input bg-panel px-2.5 text-xs">
            <option value="all">{{ $t("全部讨论串") }}</option>
            <option v-for="t in threads" :key="t.id" :value="String(t.no)">#{{ t.no }} {{ t.title.slice(0, 18) }}</option>
          </select>

          <select v-model="statusFilter" :aria-label="$t('按状态筛选')" class="h-8 max-w-full rounded-lg border border-input bg-panel px-2.5 text-xs">
            <option value="all">{{ $t("全部状态") }}</option>
            <option value="active">{{ $t("运行中 / 排队") }}</option>
            <option value="completed">{{ $t("已完成") }}</option>
            <option value="failed">{{ $t("失败 / 超时") }}</option>
            <option value="cancelled">{{ $t("已取消") }}</option>
          </select>
        </div>
      </header>

      <Loading v-if="agentsQuery.isLoading.value" class="py-10" />
      <div v-else-if="historyRuns.length" class="flex flex-col gap-2 p-3">
        <AgentCard
          v-for="r in historyRuns"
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
      <p v-else class="m-0 py-10 text-center text-[13px] text-muted-foreground">
        {{ $t("当前筛选条件下暂无子代理运行记录") }}
      </p>

      <footer v-if="agentsQuery.hasNextPage.value" class="flex justify-center border-t bg-sidebar/50 p-3">
        <button
          type="button"
          class="h-8 rounded-lg border bg-panel px-4 text-xs font-medium hover:bg-raised disabled:opacity-50"
          :disabled="agentsQuery.isFetchingNextPage.value"
          data-load-more-agents
          @click="agentsQuery.fetchNextPage()"
        >
          {{ agentsQuery.isFetchingNextPage.value ? $t("加载中…") : $t("加载更多历史记录") }}
        </button>
      </footer>
    </section>
  </div>
</template>
