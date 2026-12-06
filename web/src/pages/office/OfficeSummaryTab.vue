<script setup lang="ts">
// Office Tab 3: 项目汇总 (Project Summary)
// - Today (days=1) / This Week (days=7) toggle
// - Run count, completion rate, peak concurrency, token & estimated cost
// - Daily usage bars + read-only node load LEDs (with link to /settings/nodes)
// - Breakdown tables by role definition (by_def) and by thread (by_thread)
import { $t } from "@/i18n";
import { ArrowUpRight } from "lucide-vue-next";
import { computed, ref } from "vue";
import { RouterLink } from "vue-router";
import { useProjectAgentStats, useProjectUsage } from "@/api/queries";
import type { AgentStatsByDef, AgentStatsByThread, NodeBrief, RoleView } from "@/api/views";
import { formatDurationSeconds } from "@/components/app/agents/agents";
import DataTable, { type Column } from "@/components/common/DataTable.vue";
import Loading from "@/components/common/Loading.vue";
import Panel from "@/components/common/Panel.vue";
import StatCard from "@/components/common/StatCard.vue";
import { formatTokens, formatUSD } from "@/lib/projectSettings";
import { cn } from "@/lib/utils";
import DayBars from "@/pages/projectSettings/DayBars.vue";
import { inputTokens } from "@/pages/projectSettings/logic";
import { buildNodeRacks, roleColorOf, roleTitleMap } from "./logic";

const props = defineProps<{
  pid: string;
  nodes: NodeBrief[];
  roles: RoleView[];
}>();

const emit = defineEmits<{
  pickRole: [defName: string];
}>();

const days = ref<1 | 7>(7);
const statsQuery = useProjectAgentStats(() => props.pid, days);
const usageQuery = useProjectUsage(() => props.pid, days);

const stats = computed(() => statsQuery.data.value);
const usage = computed(() => usageQuery.data.value);
const racks = computed(() => buildNodeRacks(props.nodes));
const roleTitles = computed(() => roleTitleMap(props.roles));

const completionText = computed(() => {
  const s = stats.value;
  if (!s || !s.total) return "—";
  const raw = s.completion_rate ?? 0;
  const pct = raw > 1 ? Math.round(raw) : Math.round(raw * 100);
  return `${pct}%`;
});

const statusBreakdown = computed(() => {
  const m = stats.value?.by_status ?? {};
  const running = (m.running ?? 0) + (m.starting ?? 0) + (m.interrupted ?? 0);
  const queued = m.queued ?? 0;
  const completed = m.completed ?? 0;
  const failed = (m.failed ?? 0) + (m.timed_out ?? 0);
  return { running, queued, completed, failed };
});

const defColumns = computed<Column[]>(() => [
  { key: "def_name", header: $t("岗位") },
  { key: "total", header: $t("总次数") },
  { key: "completed", header: $t("完成 / 失败") },
  { key: "avg_duration_s", header: $t("平均耗时") },
  { key: "tokens", header: $t("输入 / 输出 Tokens") },
  { key: "cost_usd", header: $t("预估费用") },
]);

const threadColumns = computed<Column[]>(() => [
  { key: "thread", header: $t("讨论串") },
  { key: "active", header: $t("活跃") },
  { key: "completed", header: $t("完成 / 失败") },
  { key: "total", header: $t("总次数") },
  { key: "cost", header: $t("费用") },
]);

const threadCostMap = computed(() => {
  const map = new Map<number, number>();
  for (const row of usage.value?.by_thread ?? []) {
    if (row.thread_no != null) map.set(row.thread_no, row.cost_usd ?? 0);
  }
  return map;
});
</script>

<template>
  <div class="flex flex-col gap-4">
    <!-- Header + Today / 7d switch -->
    <div class="flex flex-wrap items-center justify-between gap-2">
      <div>
        <h2 class="m-0 text-[15px] font-semibold">{{ $t("项目运行与成本汇总") }}</h2>
        <p class="m-0 text-xs text-muted-foreground">{{ $t("跨讨论串的子代理吞吐、完成率、并发水位与 Token 费用") }}</p>
      </div>
      <div role="group" :aria-label="$t('统计时间窗口')" class="inline-flex rounded-lg border bg-raised p-0.5 text-xs">
        <button
          type="button"
          :class="cn('rounded-md px-3 py-1 transition-colors', days === 1 ? 'bg-panel font-semibold text-foreground shadow-sm' : 'text-muted-foreground')"
          data-summary-days="1"
          @click="days = 1"
        >
          {{ $t("今天") }}
        </button>
        <button
          type="button"
          :class="cn('rounded-md px-3 py-1 transition-colors', days === 7 ? 'bg-panel font-semibold text-foreground shadow-sm' : 'text-muted-foreground')"
          data-summary-days="7"
          @click="days = 7"
        >
          {{ $t("近 7 天") }}
        </button>
      </div>
    </div>

    <Loading v-if="statsQuery.isLoading.value && !stats" class="py-10" />
    <template v-else>
      <!-- Top 4 KPI StatCards -->
      <div class="grid grid-cols-2 gap-3 lg:grid-cols-4">
        <StatCard :label="days === 1 ? $t('今日子代理总数') : $t('近 7 天子代理总数')">
          <div class="flex flex-col gap-0.5">
            <span>{{ stats?.total ?? 0 }}</span>
            <span class="text-xs font-normal text-muted-foreground">
              {{ $t("{running} 在跑 · {queued} 排队", { running: statusBreakdown.running, queued: statusBreakdown.queued }) }}
            </span>
          </div>
        </StatCard>

        <StatCard :label="$t('完成率')">
          <div class="flex flex-col gap-0.5">
            <span class="text-[#2E7D4F] dark:text-[#5FD08A]">{{ completionText }}</span>
            <span class="text-xs font-normal text-muted-foreground">
              {{ $t("{ok} 完成 · {bad} 失败/超时", { ok: statusBreakdown.completed, bad: statusBreakdown.failed }) }}
            </span>
          </div>
        </StatCard>

        <StatCard :label="$t('并发峰值')">
          <div class="flex flex-col gap-0.5">
            <span>{{ stats?.peak_concurrency ?? 0 }}</span>
            <span class="text-xs font-normal text-muted-foreground">{{ $t("同时运行最高会话数") }}</span>
          </div>
        </StatCard>

        <StatCard :label="$t('Token 与预估费用')">
          <div class="flex flex-col gap-0.5">
            <span>{{ formatUSD(usage?.cost_usd_est ?? null) }}</span>
            <span v-if="usage" class="truncate text-xs font-normal text-muted-foreground">
              {{ $t("入 {inTok} · 出 {outTok}", { inTok: formatTokens(inputTokens(usage.tokens)), outTok: formatTokens(usage.tokens.output) }) }}
            </span>
          </div>
        </StatCard>
      </div>

      <!-- Daily Cost Bars + Node Load Read-only LEDs -->
      <div class="grid grid-cols-1 gap-4 lg:grid-cols-2">
        <Panel padding="sm" :title="$t('费用趋势')">
          <DayBars v-if="usage?.by_day?.length" :by-day="usage.by_day" :days="days === 1 ? 7 : days" />
          <p v-else class="m-0 py-6 text-center text-xs text-muted-foreground">{{ $t("所选时间范围内暂无 Token 用量记录") }}</p>
        </Panel>

        <Panel padding="sm" :title="$t('节点槽位负载')">
          <template #action>
            <RouterLink
              to="/settings/nodes"
              class="inline-flex h-7 items-center gap-1 rounded-md border bg-panel px-2.5 text-xs font-medium hover:bg-raised"
            >
              {{ $t("去节点页") }} <ArrowUpRight class="size-3.5" />
            </RouterLink>
          </template>

          <div v-if="racks.length" class="flex flex-col gap-2.5">
            <div v-for="n in racks" :key="n.id" class="flex flex-col gap-1">
              <div class="flex items-center justify-between gap-2 text-xs">
                <span class="font-mono font-semibold" :class="!n.online && 'text-muted-foreground'">{{ n.name }}</span>
                <span class="inline-flex items-center gap-2 text-muted-foreground">
                  <span>{{ n.online ? $t("{active} / {slots} 槽位", { active: n.active, slots: n.slots || n.active }) : $t("离线") }}</span>
                  <span class="inline-flex gap-0.5">
                    <span
                      v-for="(led, li) in n.leds"
                      :key="li"
                      :class="
                        cn(
                          'h-2.5 w-1.5 rounded-[1.5px]',
                          led === 'on'
                            ? 'bg-[#2E7D4F] dark:bg-[#5FD08A]'
                            : led === 'warn'
                              ? 'bg-[hsl(var(--warn))]'
                              : led === 'offline'
                                ? 'bg-destructive/60'
                                : 'bg-border',
                        )
                      "
                    />
                  </span>
                </span>
              </div>
              <div class="h-1.5 overflow-hidden rounded-full bg-raised">
                <div
                  :class="cn('h-full rounded-full transition-all', n.slots && n.active >= n.slots ? 'bg-[hsl(var(--warn))]' : 'bg-[#2F6FDB]')"
                  :style="{ width: n.online && n.slots ? `${Math.min(100, Math.round((n.active / n.slots) * 100))}%` : '0%' }"
                />
              </div>
            </div>
          </div>
          <p v-else class="m-0 py-6 text-center text-xs text-muted-foreground">{{ $t("当前项目暂无节点记录") }}</p>
        </Panel>
      </div>

      <!-- By Role Table -->
      <Panel padding="sm" :title="$t('按岗位统计')">
        <DataTable
          :columns="defColumns"
          :rows="stats?.by_def ?? []"
          :row-key="(r: AgentStatsByDef) => `${r.def_kind}:${r.def_name}`"
          :empty="$t('暂无岗位运行统计')"
          :min-width="560"
        >
          <template #cell-def_name="{ row }">
            <button
              type="button"
              class="inline-flex items-center gap-1.5 font-medium hover:text-brand hover:underline"
              @click="emit('pickRole', row.def_name)"
            >
              <span class="size-2 rounded-[2px]" :style="{ background: roleColorOf(row.def_name, roles) }" />
              <span>{{ roleTitles.get(row.def_name) ?? row.def_name }}</span>
              <code class="font-mono text-xs text-muted-foreground">{{ row.def_name }}</code>
            </button>
          </template>
          <template #cell-total="{ row }">
            <span class="font-mono">{{ row.total }}</span>
          </template>
          <template #cell-completed="{ row }">
            <span class="font-mono">
              <span class="text-[#2E7D4F] dark:text-[#5FD08A]">{{ row.completed }}</span>
              <span class="text-muted-foreground"> / </span>
              <span :class="row.failed ? 'text-destructive' : 'text-muted-foreground'">{{ row.failed }}</span>
            </span>
          </template>
          <template #cell-avg_duration_s="{ row }">{{ formatDurationSeconds(row.avg_duration_s) }}</template>
          <template #cell-tokens="{ row }">
            <span class="font-mono text-xs text-muted-foreground">{{ formatTokens(row.input_tokens) }} / {{ formatTokens(row.output_tokens) }}</span>
          </template>
          <template #cell-cost_usd="{ row }">
            <span class="font-mono">${{ (row.cost_usd ?? 0).toFixed(2) }}</span>
          </template>
        </DataTable>
      </Panel>

      <!-- By Thread Table -->
      <Panel padding="sm" :title="$t('按讨论串统计')">
        <DataTable
          :columns="threadColumns"
          :rows="stats?.by_thread ?? []"
          :row-key="(r: AgentStatsByThread) => String(r.thread_no)"
          :empty="$t('暂无讨论串运行统计')"
          :min-width="540"
        >
          <template #cell-thread="{ row }">
            <RouterLink :to="`/projects/${pid}/threads/${row.thread_no}`" class="inline-flex max-w-[360px] items-center gap-1.5 hover:underline">
              <strong class="font-mono text-brand">#{{ row.thread_no }}</strong>
              <span class="truncate">{{ row.thread_title }}</span>
            </RouterLink>
          </template>
          <template #cell-active="{ row }">
            <span class="font-mono" :class="row.active ? 'font-semibold text-[#2F6FDB] dark:text-[#7AA8FF]' : 'text-muted-foreground'">{{ row.active }}</span>
          </template>
          <template #cell-completed="{ row }">
            <span class="font-mono">
              <span class="text-[#2E7D4F] dark:text-[#5FD08A]">{{ row.completed }}</span>
              <span class="text-muted-foreground"> / </span>
              <span :class="row.failed ? 'text-destructive' : 'text-muted-foreground'">{{ row.failed }}</span>
            </span>
          </template>
          <template #cell-total="{ row }">
            <span class="font-mono">{{ row.total }}</span>
          </template>
          <template #cell-cost="{ row }">
            <span class="font-mono">${{ (threadCostMap.get(row.thread_no) ?? 0).toFixed(2) }}</span>
          </template>
        </DataTable>
      </Panel>
    </template>
  </div>
</template>
