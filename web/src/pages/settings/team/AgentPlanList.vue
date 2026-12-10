<script setup lang="ts">
// A role's agent configurations (#70): one row each with runtime, model, effort (#157; empty = the role's), candidate nodes and an
// on/off switch, reordered by dragging its handle (touch: long press; keyboard: arrow keys on the handle)
// or removed; "添加方案" appends one. For the lead and the coordinator the first enabled row is the default (#143). The same runtime may appear
// in several rows (Claude with opus on node A, with sonnet on node B). Each row says how many of
// its candidate nodes can run its runtime now; a runtime (or node) no node can run now is not
// offered for a new choice. Emits the whole list; the card keeps the draft.
import { $t } from "@/i18n";
import { GripVertical, Info, Plus, Trash2 } from "lucide-vue-next";
import { computed } from "vue";
import { useNodes, useRuntimeCaps } from "@/api/queries";
import type { RoleView } from "@/api/views";
import IconButton from "@/components/common/IconButton.vue";
import StatusBadge from "@/components/common/StatusBadge.vue";
import {
  agentKey,
  agentReadiness,
  defaultAgentIndex,
  MAX_AGENTS,
  moveAgent,
  newAgent,
  patchAgent,
  readinessText,
  removeAgent,
  reorderAgents,
  roleAgents,
  scheduleOf,
  runtimeUsable,
  setAgentRuntime,
  toggleAgent,
  type RoleAgent,
} from "@/lib/agents";
import { SUPPORT } from "@/lib/builtinTools";
import { effortChoices, effortLabel } from "@/lib/projectSettings";
import { useDragSort } from "@/lib/dragSort";
import { RUNTIME_SPECS, runtimeLabel, type Runtime } from "@/lib/runtimes";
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
// A runtime no node can run now is not offered for a new choice (the server refuses it); until the
// node list arrives nothing is judged and 添加方案 waits.
const loaded = computed(() => Array.isArray(nodes.data.value));
const blocked = (rt: Runtime) => loaded.value && !runtimeUsable(rt, nodeList.value);
const fresh = computed(() => newAgent(nodeList.value));
// How far the role's 内置工具 setting reaches each row's runtime (the server's capability table).
const caps = useRuntimeCaps();
const support = (a: RoleAgent) => {
  const level = caps.value.find((c) => c.id === a.runtime)?.builtin_tools;
  return level && SUPPORT[level];
};
const enabledCount = computed(() => list.value.filter((a) => a.enabled).length);
const schedule = computed(() => scheduleOf(props.role.tier));
const countLabel = computed(() =>
  enabledCount.value === list.value.length
    ? $t("共 {n} 个方案", { n: list.value.length })
    : $t("已启用 {on}/{n} 个方案", { on: enabledCount.value, n: list.value.length }),
);
const noNode = $t("没有可用节点，先让节点上线并安装、登录 agent");
// Each agent's own effort; empty shows the role's (the old single setting) without writing it into the agent.
const efforts = (a: RoleAgent) => effortChoices(a.runtime).filter((e) => e.value);
const inherited = computed(() => (props.role.effort ? $t("继承 {e}", { e: effortLabel(props.role.effort) }) : $t("默认 effort")));
const keepOne = () => toast.info($t("至少要启用一个 agent 方案"));

const set = (next: RoleAgent[] | null) => (next ? emit("change", next) : keepOne());
const patch = (i: number, p: Partial<RoleAgent>) => set(patchAgent(list.value, i, p));
const add = () => fresh.value && set([...list.value, fresh.value]);

// Drag the handle to reorder (the rows render in the previewed order while dragging).
const rows = computed(() => list.value.map((a, i) => ({ id: agentKey(a, i), a, i })));
const sorter = useDragSort({ enabled: () => list.value.length > 1, onDrop: (_g, keys) => set(reorderAgents(list.value, keys)) });
const shown = computed(() => sorter.order("agents", rows.value));
// The default follows the row's place, the previewed one while dragging.
const defaultId = computed(() => shown.value[defaultAgentIndex(props.role.tier, shown.value.map((r) => r.a))]?.id);
const keys = () => rows.value.map((r) => r.id);
const KEY_MOVES: Record<string, number> = { ArrowUp: -1, ArrowDown: 1 };
function onHandleKey(e: KeyboardEvent, i: number) {
  const delta = KEY_MOVES[e.key];
  if (!delta) return;
  e.preventDefault();
  set(moveAgent(list.value, i, delta));
}
</script>

<template>
  <div class="flex flex-col gap-2 text-[13px]" data-agent-plans>
    <div class="flex items-start gap-2 rounded-[9px] bg-raised/60 px-2.5 py-2 text-xs leading-[18px] text-[#4A4843] dark:text-foreground/80" data-agent-order-note>
      <Info class="mt-0.5 size-3.5 shrink-0 text-muted-foreground" />
      <span class="flex min-w-0 flex-1 flex-col">
        <span>{{ schedule.rule }}</span>
        <span class="text-muted-foreground">{{ schedule.order }}</span>
      </span>
      <span v-if="list.length > 1" class="shrink-0 text-muted-foreground" data-agent-count>{{ countLabel }}</span>
    </div>
    <div class="flex flex-col gap-2" data-drag-group="agents">
    <div
      v-for="{ id, a, i } in shown"
      :key="id"
      :data-drag-id="id"
      :class="['flex gap-1.5 rounded-lg border py-2 pl-1 pr-2.5', a.enabled ? '' : 'opacity-60', sorter.dragging.value === id ? 'shadow-md ring-1 ring-[#2563EB]/40' : '']"
      data-agent-row
    >
      <button
        type="button"
        class="flex w-6 shrink-0 cursor-grab touch-none select-none items-start justify-center rounded pt-2 text-muted-foreground hover:bg-accent hover:text-foreground active:cursor-grabbing disabled:cursor-default disabled:opacity-40"
        :disabled="list.length < 2"
        :aria-label="$t('拖动排序方案 {n}（也可以用上下方向键）', { n: i + 1 })"
        :title="$t('拖动排序；手机上长按后拖动')"
        data-agent-handle
        @pointerdown="(e: PointerEvent) => sorter.press(e, 'agents', id, keys())"
        @keydown="(e: KeyboardEvent) => onHandleKey(e, i)"
      >
        <GripVertical class="size-4" :stroke-width="1.8" />
      </button>
      <div class="flex min-w-0 flex-1 flex-col gap-1.5">
      <div class="grid grid-cols-1 items-center gap-2 min-[480px]:grid-cols-[8rem_minmax(0,1fr)_7rem]">
        <el-select
          :model-value="a.runtime"
          class="at-select-36 at-text-13"
          :aria-label="$t('方案 {n} 的 agent', { n: i + 1 })"
          @update:model-value="(runtime: Runtime) => set(setAgentRuntime(list, i, runtime))"
        >
          <el-option v-for="r in RUNTIME_SPECS" :key="r.id" :value="r.id" :label="r.label" :disabled="r.id !== a.runtime && blocked(r.id)">
            <span class="flex w-full items-center justify-between gap-3">
              <span>{{ r.label }}</span>
              <span v-if="blocked(r.id)" class="text-xs text-muted-foreground" data-runtime-blocked>{{ $t("没有可用节点") }}</span>
            </span>
          </el-option>
        </el-select>
        <RoleModelSelect :runtime="a.runtime" :roles="roles" :model-value="a.model ?? ''" @update:model-value="(model: string) => patch(i, { model })" />
        <el-select
          v-if="efforts(a).length"
          :model-value="a.effort || undefined"
          clearable
          class="at-select-36 at-text-13"
          :placeholder="inherited"
          :aria-label="$t('方案 {n} 的 effort', { n: i + 1 })"
          data-agent-effort
          @update:model-value="(effort?: string) => patch(i, { effort: effort || undefined })"
        >
          <el-option v-for="e in efforts(a)" :key="e.value" :value="e.value" :label="e.label" />
        </el-select>
        <span v-else class="px-1 text-xs text-muted-foreground" :title="$t('{rt} 的思考强度随模型走，方案里不设', { rt: runtimeLabel(a.runtime) })" data-agent-no-effort>—</span>
      </div>
      <div class="flex min-w-0 items-center gap-1">
        <NodePicker class="min-w-0 flex-1" :runtime="a.runtime" :model-value="a.node_ids ?? []" @update:model-value="(node_ids: string[]) => patch(i, { node_ids })" />
        <span class="flex shrink-0 items-center gap-0.5">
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
          <span v-if="id === defaultId" class="mr-1 rounded bg-[#EFF6FF] px-1 text-[#2563EB]" data-agent-default>{{ $t("默认") }}</span>{{ readinessText(readiness(a)) }}<template v-if="!a.enabled"> · {{ $t("已停用") }}</template>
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
    </div>
    </div>
    <span v-for="m in errors?.get(-1) ?? []" :key="m" class="text-[11px] leading-4 text-destructive" data-agent-error>{{ m }}</span>
    <span class="flex flex-wrap items-center justify-between gap-2">
      <span v-if="loaded && !fresh" class="text-[11px] leading-4 text-[hsl(var(--warn))]" data-agent-no-node>{{ noNode }}</span>
      <el-button text size="small" class="!ml-auto" :disabled="list.length >= MAX_AGENTS || !fresh" :title="loaded && !fresh ? noNode : undefined" @click="add"><Plus class="mr-1 size-3.5" />{{ $t("添加方案") }}</el-button>
    </span>
  </div>
</template>
