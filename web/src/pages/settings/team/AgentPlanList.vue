<script setup lang="ts">
// A role's agent configurations (#70): one row each with runtime, model, candidate nodes and an
// on/off switch, moved up/down or removed; "添加方案" appends one. The same runtime may appear
// in several rows (Claude with opus on node A, with sonnet on node B). Each row says how many of
// its candidate nodes can run its runtime now. Emits the whole list; the card keeps the draft.
import { $t } from "@/i18n";
import { ArrowDown, ArrowUp, Plus, Trash2 } from "lucide-vue-next";
import { computed } from "vue";
import { useNodes, useRuntimeCaps } from "@/api/queries";
import type { RoleView } from "@/api/views";
import IconButton from "@/components/common/IconButton.vue";
import StatusBadge from "@/components/common/StatusBadge.vue";
import { agentReadiness, MAX_AGENTS, moveAgent, newAgent, patchAgent, readinessText, removeAgent, roleAgents, setAgentRuntime, toggleAgent, type RoleAgent } from "@/lib/agents";
import { SUPPORT } from "@/lib/builtinTools";
import { RUNTIME_SPECS, type Runtime } from "@/lib/runtimes";
import { toast } from "@/lib/toast";
import NodePicker from "./NodePicker.vue";
import RoleModelSelect from "./RoleModelSelect.vue";

const props = defineProps<{
  role: RoleView;
  roles?: RoleView[];
  errors?: Map<number, string[]>;
}>();
const emit = defineEmits<{ change: [agents: RoleAgent[]] }>();
const list = computed(() => roleAgents(props.role));
const nodes = useNodes();
const nodeList = computed(() => (Array.isArray(nodes.data.value) ? nodes.data.value : []));
const readiness = (a: RoleAgent) => agentReadiness(a, nodeList.value);
// How far the role's 内置工具 setting reaches each row's runtime (the server's capability table).
const caps = useRuntimeCaps();
const support = (a: RoleAgent) => {
  const level = caps.value.find((c) => c.id === a.runtime)?.builtin_tools;
  return level && SUPPORT[level];
};
const enabledCount = computed(() => list.value.filter((a) => a.enabled).length);
const spread = computed(() => enabledCount.value > 1);
const countLabel = computed(() =>
  enabledCount.value === list.value.length
    ? $t("共 {n} 个方案", { n: list.value.length })
    : $t("已启用 {on}/{n} 个方案", { on: enabledCount.value, n: list.value.length }),
);
const keepOne = () => toast.info($t("至少要启用一个 agent 方案"));

const set = (next: RoleAgent[] | null) => (next ? emit("change", next) : keepOne());
const patch = (i: number, p: Partial<RoleAgent>) => set(patchAgent(list.value, i, p));
const add = () => set([...list.value, newAgent()]);
</script>

<template>
  <div class="flex flex-col gap-2 text-[13px]" data-agent-plans>
    <div class="flex items-center justify-between gap-2 text-xs text-muted-foreground">
      <span>{{ $t("agent 方案") }}</span>
      <span v-if="list.length > 1" data-agent-count>{{ countLabel }}</span>
    </div>
    <div v-for="(a, i) in list" :key="a.id || `new-${i}`" :class="['flex flex-col gap-1.5 rounded-lg border px-2.5 py-2', a.enabled ? '' : 'opacity-60']" data-agent-row>
      <div class="grid grid-cols-1 items-center gap-2 min-[480px]:grid-cols-[8rem_minmax(0,1fr)]">
        <el-select
          :model-value="a.runtime"
          class="at-select-36 at-text-13"
          :aria-label="$t('方案 {n} 的 agent', { n: i + 1 })"
          @update:model-value="(runtime: Runtime) => set(setAgentRuntime(list, i, runtime))"
        >
          <el-option v-for="r in RUNTIME_SPECS" :key="r.id" :value="r.id" :label="r.label" />
        </el-select>
        <RoleModelSelect :runtime="a.runtime" :roles="roles" :model-value="a.model ?? ''" @update:model-value="(model: string) => patch(i, { model })" />
      </div>
      <div class="flex min-w-0 items-center gap-1">
        <NodePicker class="min-w-0 flex-1" :model-value="a.node_ids ?? []" @update:model-value="(node_ids: string[]) => patch(i, { node_ids })" />
        <span class="flex shrink-0 items-center gap-0.5">
          <IconButton :label="$t('上移')" :disabled="i === 0" @click="set(moveAgent(list, i, -1))"><ArrowUp :stroke-width="1.8" /></IconButton>
          <IconButton :label="$t('下移')" :disabled="i === list.length - 1" @click="set(moveAgent(list, i, 1))"><ArrowDown :stroke-width="1.8" /></IconButton>
          <IconButton :label="$t('删除方案')" @click="set(removeAgent(list, i))"><Trash2 :stroke-width="1.8" /></IconButton>
          <el-switch
            :model-value="a.enabled"
            :aria-label="$t('启用方案 {n}', { n: i + 1 })"
            class="at-switch-blue ml-1"
            @change="(v: string | number | boolean) => set(toggleAgent(list, i, Boolean(v)))"
          />
        </span>
      </div>
      <span class="flex items-start justify-between gap-2">
        <span v-if="readiness(a).ready === 0" class="text-[11px] leading-4 text-[hsl(var(--warn))]" data-agent-unready>
          {{ $t("候选节点里没有能运行这个 agent 的（离线、没安装或没登录），这个方案暂时用不上") }}
        </span>
        <span v-else class="text-[11px] leading-4 text-muted-foreground">
          {{ readinessText(readiness(a)) }}<template v-if="!a.enabled"> · {{ $t("已停用") }}</template>
        </span>
        <StatusBadge
          v-if="support(a)"
          :tone="support(a)!.tone"
          :label="$t('内置工具：{level}', { level: support(a)!.label })"
          :title="support(a)!.note"
          class="shrink-0 px-2 py-px text-[11px] font-normal"
          data-builtin-support
        />
      </span>
      <span v-for="m in errors?.get(i) ?? []" :key="m" class="text-[11px] leading-4 text-destructive" data-agent-error>{{ m }}</span>
    </div>
    <span v-for="m in errors?.get(-1) ?? []" :key="m" class="text-[11px] leading-4 text-destructive" data-agent-error>{{ m }}</span>
    <span class="flex flex-wrap items-center justify-between gap-2">
      <span v-if="spread" class="text-[11px] leading-4 text-muted-foreground">{{ $t("新会话按用量和会话数在各方案间分摊，顺序只用于显示") }}</span>
      <el-button text size="small" class="!ml-auto" :disabled="list.length >= MAX_AGENTS" @click="add"><Plus class="mr-1 size-3.5" />{{ $t("添加方案") }}</el-button>
    </span>
  </div>
</template>
