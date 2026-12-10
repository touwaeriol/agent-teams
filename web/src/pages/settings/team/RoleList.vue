<script setup lang="ts">
// The roles as a compact list (#157): who (the role's look, name, tier, key, an orange dot when edited), the tier's
// scheduling tag and agent plans (switched off struck through, no usable node in orange), the state and the compaction threshold
// (inherited grey, own bold, over a model's window orange). A row opens its role. `wide` while no role is open on a
// wide screen; `narrow` beside the open role; `stack` on a phone.
import Card from "@/components/app/Card.vue";
import { $t } from "@/i18n";
import { ChevronRight } from "lucide-vue-next";
import { computed } from "vue";
import { useNodes } from "@/api/queries";
import type { RoleDefaults, RoleView } from "@/api/views";
import { agentCompact, compactProblem, effectiveThreshold, overWindow, tokenText } from "@/lib/compact";
import { isPlatformOnly, isReadOnly, LEVEL, permissionMode, roleName } from "@/lib/roles";
import { cn } from "@/lib/utils";
import { scheduleOf } from "@/lib/agents";
import type { OfficeLayout } from "@/office";
import RoleAvatar from "./RoleAvatar.vue";
import { planSummary, roleReadiness } from "./team";

export type ListMode = "wide" | "narrow" | "stack";
const props = defineProps<{ roles: RoleView[]; layout: OfficeLayout; mode: ListMode; selected: number | null; changed: Set<number>; failed: Set<number>; defaults: RoleDefaults; windows?: Record<string, number> | null }>();
const emit = defineEmits<{ open: [i: number] }>();
const nodes = useNodes();
const nodeList = computed(() => (Array.isArray(nodes.data.value) ? nodes.data.value : null));
const team = computed(() => tokenText(props.defaults.compact_at_tokens) || $t("runtime 默认"));

const GRID: Record<ListMode, string> = {
  wide: "grid grid-cols-[minmax(200px,1.1fr)_minmax(0,1.8fr)_minmax(0,1.5fr)_9.5rem_1rem] items-center gap-4 px-4",
  narrow: "grid grid-cols-[minmax(0,1.2fr)_minmax(0,1fr)_6.5rem_1rem] items-center gap-3 px-3.5",
  stack: "flex items-center gap-3 px-4",
};

function rowOf(r: RoleView, i: number) {
  const plans = planSummary(r, nodeList.value);
  const ready = roleReadiness(r, nodeList.value);
  const eff = effectiveThreshold(r, props.defaults);
  const bad = !!compactProblem(r.compact_at_tokens);
  const over = !bad && !!overWindow(agentCompact(r, eff.tokens, props.windows));
  const flags = [isReadOnly(r) && $t("只读"), isPlatformOnly(r) && $t("只用平台工具"), permissionMode(r) === "ask" && $t("逐条问")].filter(Boolean) as string[];
  return {
    r,
    i,
    plans,
    on: plans.filter((p) => !p.off).length,
    unready: !!ready && ready.total > 0 && ready.ready === 0,
    ready,
    own: eff.source === "role",
    threshold: eff.source === "role" ? tokenText(r.compact_at_tokens) : $t("继承 {v}", { v: team.value }),
    bad,
    over,
    flags,
  };
}
const rows = computed(() => props.roles.map(rowOf));
const overridden = computed(() => rows.value.filter((x) => x.own).length);
// The tier's scheduling tag in front of its plans, in the tier's colours.
const MODE_TAG = "shrink-0 whitespace-nowrap rounded-[5px] border border-current/20 px-1.5 text-[10.5px] leading-4";
const modeStyle = (r: RoleView) => ({ background: LEVEL[r.tier].bg, color: LEVEL[r.tier].fg });
const SHOWN: Record<ListMode, number> = { wide: 3, narrow: 1, stack: 2 };
const shownPlans = (plans: ReturnType<typeof planSummary>) => plans.slice(0, SHOWN[props.mode]);
</script>

<template>
  <div class="flex min-w-0 flex-col gap-2">
    <Card as="div" class="overflow-hidden rounded-xl p-0" role="list" :aria-label="$t('岗位列表')" data-role-list>
      <div v-if="mode !== 'stack'" :class="cn(GRID[mode], 'h-9 border-b bg-raised/40 text-xs text-muted-foreground')" aria-hidden="true">
        <span>{{ $t("岗位") }}</span>
        <span>{{ $t("Agent 方案") }}</span>
        <span v-if="mode === 'wide'">{{ $t("状态") }}</span>
        <span>{{ $t("压缩阈值") }}</span>
        <span />
      </div>
      <button
        v-for="x in rows"
        :key="x.r.id || `new-${x.i}`"
        type="button"
        role="listitem"
        :aria-current="selected === x.i || undefined"
        :class="cn(GRID[mode], 'min-h-[52px] w-full border-b py-2 text-left text-[13px] last:border-b-0 hover:bg-raised/50', selected === x.i && 'bg-[#EFF6FF] hover:bg-[#EFF6FF] dark:bg-info/15')"
        :data-role-row="x.r.role"
        @click="emit('open', x.i)"
      >
        <span class="flex min-w-0 items-center gap-2.5">
          <RoleAvatar :role="x.r" :layout="layout" :size="mode === 'stack' ? 40 : 34" />
          <span class="flex min-w-0 flex-col">
            <span class="flex min-w-0 items-center gap-1.5">
              <span class="truncate font-medium">{{ roleName(x.r) }}</span>
              <span v-if="mode !== 'narrow'" class="shrink-0 rounded-full px-1.5 py-px text-[10.5px]" :style="{ background: LEVEL[x.r.tier].bg, color: LEVEL[x.r.tier].fg }">{{ LEVEL[x.r.tier].label }}</span>
              <span v-if="changed.has(x.i)" class="size-1.5 shrink-0 rounded-full bg-brand" :title="$t('未保存')" data-role-changed />
              <span v-if="failed.has(x.i)" class="size-1.5 shrink-0 rounded-full bg-bad" :title="$t('保存时有问题')" />
            </span>
            <span class="at-mono truncate text-[11px] text-muted-foreground">{{ x.r.role }}</span>
            <span v-if="mode === 'stack'" class="mt-0.5 flex min-w-0 flex-col gap-0.5 text-xs">
              <span class="flex min-w-0 items-center gap-1.5">
                <span :class="MODE_TAG" :style="modeStyle(x.r)" data-schedule-mode>{{ scheduleOf(x.r.tier).mode }}</span>
                <span class="truncate"><template v-for="(p, j) in shownPlans(x.plans)" :key="j"><template v-if="j > 0"> / </template><span :class="cn('at-mono', p.off && 'text-muted-foreground line-through', p.unready && 'text-warn')">{{ p.label }}</span></template></span>
              </span>
              <span class="text-muted-foreground">
                <span v-if="x.unready" class="text-warn">{{ $t("无可用节点") }}</span><template v-else>{{ $t("{on}/{n} 启用", { on: x.on, n: x.plans.length }) }}</template>
                · {{ $t("阈值") }} <span :class="cn(x.own && 'font-semibold text-foreground', (x.over || x.bad) && 'text-warn')">{{ x.threshold }}<template v-if="x.over"> ⚠</template></span>
              </span>
            </span>
          </span>
        </span>
        <template v-if="mode !== 'stack'">
          <span class="flex min-w-0 items-center gap-1 truncate text-xs">
            <span :class="MODE_TAG" :style="modeStyle(x.r)" data-schedule-mode>{{ scheduleOf(x.r.tier).mode }}</span>
            <span v-for="(p, j) in shownPlans(x.plans)" :key="j" :class="cn('at-mono truncate rounded bg-raised px-1.5 py-0.5', p.off && 'text-muted-foreground line-through', p.unready && 'bg-warn/10 text-warn')">{{ p.label }}</span>
            <span v-if="x.plans.length > shownPlans(x.plans).length" class="shrink-0 text-muted-foreground">+{{ x.plans.length - shownPlans(x.plans).length }}</span>
          </span>
          <span v-if="mode === 'wide'" class="flex min-w-0 flex-wrap items-center gap-1.5 text-xs text-muted-foreground">
            <span>{{ $t("{on}/{n} 方案启用", { on: x.on, n: x.plans.length }) }}</span>
            <span v-if="x.unready" class="text-warn">· {{ $t("无可用节点") }}</span>
            <span v-else-if="x.ready">· {{ $t("{ready}/{total} 节点就绪", x.ready) }}</span>
            <span v-for="f in x.flags" :key="f" class="rounded bg-raised px-1.5 py-px text-[11px]">{{ f }}</span>
          </span>
          <span class="flex min-w-0 items-center gap-1.5 text-xs" data-role-threshold>
            <span :class="cn('at-mono truncate', x.own ? 'font-semibold' : 'text-muted-foreground', (x.over || x.bad) && 'text-warn')">{{ x.threshold }}<template v-if="x.over"> ⚠</template></span>
            <span v-if="mode === 'wide'" class="truncate text-[11px] text-muted-foreground">{{ x.bad ? $t("有问题") : x.over ? $t("超过模型上下文") : x.own ? $t("已覆盖") : $t("团队默认") }}</span>
          </span>
        </template>
        <ChevronRight class="ml-auto size-4 shrink-0 text-muted-foreground" />
      </button>
    </Card>
    <p v-if="mode === 'wide'" class="flex justify-between gap-3 px-1 text-xs text-muted-foreground">
      <span>{{ $t("点击一行打开详情 · Agent 方案在详情里拖动排序") }}</span>
      <span>{{ $t("{n} 个岗位 · {m} 个覆盖了压缩阈值", { n: roles.length, m: overridden }) }}</span>
    </p>
  </div>
</template>
