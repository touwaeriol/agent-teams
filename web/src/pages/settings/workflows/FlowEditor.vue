<script setup lang="ts">
// The flow chart editor: steps are boxes, edges are arrows. Drag a box to move it, drag from its
// out dot to another box to connect them (然后); click a box or an arrow to edit it in the panel
// floating over the canvas. Several arrows out of one step run in parallel; a step several arrows lead into shows
// a join badge saying what it waits for (JoinScenarios). #93: a step may name an agent and model, be done by several
// members (多人独立), or be a meeting that merges the reviews; 插入多人会审 spreads that pattern into plain steps.
// The canvas takes the whole width and fits the chart into view on open, after 自动排列 and on 适配视图.
import { $t } from "@/i18n";
import "@vue-flow/core/dist/style.css";
import "@vue-flow/core/dist/theme-default.css";
import "@vue-flow/controls/dist/style.css";
import { Background } from "@vue-flow/background";
import { Controls } from "@vue-flow/controls";
import { MarkerType, VueFlow, useVueFlow, type Connection, type Edge, type Node, type NodeDragEvent } from "@vue-flow/core";
import { CircleHelp, Maximize, Plus, Trash2, Users, Wand2, X } from "lucide-vue-next";
import { computed, nextTick, ref, useId } from "vue";
import type { FlowDraft, FlowEdge, FlowStep, RoleView } from "@/api/views";
import Field from "@/components/common/Field.vue";
import {
  EDGE_KINDS,
  STEP_KINDS,
  addEdge,
  edgeKey,
  flowDirection,
  kindLabel,
  layout,
  newStepId,
  removeEdge,
  removeStep,
  roleLabel,
  type EdgeKind,
  type FlowDirection,
  type RoleChoice,
  type StepKind,
} from "./flow";
import { joinScenarios } from "./join";
import MeetFields from "./MeetFields.vue";
import { agentChoices, agentTag, copies, estimate, insertPanel, joinBadge, kindPatch, type PanelOptions } from "./panel";
import PanelDialog from "./PanelDialog.vue";
import StepAgentFields from "./StepAgentFields.vue";
import StepNode, { type StepNodeData } from "./StepNode.vue";

const props = withDefaults(defineProps<{ modelValue: FlowDraft; roles: RoleChoice[]; team?: RoleView[] }>(), { team: () => [] });
const emit = defineEmits<{ "update:modelValue": [d: FlowDraft] }>();
const selected = ref<{ kind: "step"; id: string } | { kind: "edge"; key: string } | null>(null);

const steps = computed(() => props.modelValue.steps ?? []);
const edges = computed(() => props.modelValue.edges ?? []);
/** The editor is keyed by flow, so the direction is read once from how the chart is drawn. */
const dir = ref<FlowDirection>(flowDirection(steps.value, edges.value));
const flowId = useId();
const { fitView, updateNodeInternals } = useVueFlow(flowId);
/** Fit the whole chart (never zoomed past 100%) once the moved boxes are rendered; handles are re-measured since a turn moves them. */
const fit = () =>
  nextTick(() => {
    updateNodeInternals();
    requestAnimationFrame(() => fitView({ padding: 0.12, maxZoom: 1 }));
  });
const TONE: Record<string, string> = {
  work: "bg-sky-500/10 text-sky-700 dark:text-sky-300",
  review: "bg-amber-500/15 text-amber-700 dark:text-amber-300",
  decision: "bg-violet-500/15 text-violet-700 dark:text-violet-300",
  approval: "bg-emerald-500/15 text-emerald-700 dark:text-emerald-300",
  meeting: "bg-rose-500/15 text-rose-700 dark:text-rose-300",
};

const known = computed(() => new Set(props.roles.map((r) => r.value)));
const allAgents = computed(() => agentChoices(props.team));
const joins = computed(() => new Map(joinScenarios(props.modelValue).map((j) => [j.step, joinBadge(j, stepName)])));
function cost(id: string) {
  const e = estimate(props.modelValue, id);
  return e && $t("约 {tasks} 个任务，约单人的 {times} 倍", { ...e });
}
const nodeData = (s: FlowStep): StepNodeData => ({
  name: s.name || $t("未命名"),
  who: roleLabel(s.role, props.roles),
  kind: kindLabel(s.kind),
  tone: TONE[s.kind ?? "work"] ?? "",
  missing: !!s.role && !known.value.has(s.role),
  optional: !!s.optional,
  dir: dir.value,
  agent: agentTag(s, allAgents.value),
  copies: copies(s),
  meeting: s.kind === "meeting",
  join: joins.value.get(s.id),
  cost: cost(s.id),
});
const nodes = computed<Node[]>(() =>
  steps.value.map((s) => ({
    id: s.id,
    type: "step",
    position: { x: s.x ?? 0, y: s.y ?? 0 },
    selected: selected.value?.kind === "step" && selected.value.id === s.id,
    data: nodeData(s),
  })),
);
const flowEdges = computed<Edge[]>(() =>
  edges.value.map((e) => {
    const reject = e.kind === "reject";
    const branch = e.kind === "branch";
    const on = selected.value?.kind === "edge" && selected.value.key === edgeKey(e);
    const color = on ? "#d97706" : reject ? "#c2410c" : branch ? "#2563eb" : "#8a8780";
    return {
      id: edgeKey(e),
      source: e.from,
      target: e.to,
      type: reject ? "smoothstep" : "default",
      label: e.label || (reject ? $t("退回") : branch ? $t("条件？") : ""),
      animated: false,
      selected: on,
      markerEnd: { type: MarkerType.ArrowClosed, color },
      style: { stroke: color, strokeWidth: on ? 2.6 : 1.6, ...(reject ? { strokeDasharray: "6 4" } : {}) },
      labelStyle: { fill: color, fontSize: "12px" },
    };
  }),
);

const step = computed(() => (selected.value?.kind === "step" ? steps.value.find((s) => s.id === (selected.value as { id: string }).id) : undefined));
const edge = computed(() => (selected.value?.kind === "edge" ? edges.value.find((e) => edgeKey(e) === (selected.value as { key: string }).key) : undefined));

function put(patch: Partial<FlowDraft>) {
  emit("update:modelValue", { ...props.modelValue, ...patch });
}

function patchStep(id: string, patch: Partial<FlowStep>) {
  put({ steps: steps.value.map((s) => (s.id === id ? { ...s, ...patch } : s)) });
}

function patchEdge(key: string, patch: Partial<FlowEdge>) {
  const old = edges.value.find((e) => edgeKey(e) === key);
  if (!old) return;
  const changed = { ...old, ...patch };
  if (edgeKey(changed) !== key && edges.value.some((e) => edgeKey(e) === edgeKey(changed))) return; // would duplicate another arrow
  put({ edges: edges.value.map((e) => (edgeKey(e) === key ? changed : e)) });
  selected.value = { kind: "edge", key: edgeKey(changed) };
}

/** A new step goes after the last one along the reading direction. */
function addStep() {
  const id = newStepId(steps.value);
  const at = dir.value === "TB" ? { x: 0, y: Math.max(-120, ...steps.value.map((s) => s.y ?? 0)) + 120 } : { x: Math.max(-240, ...steps.value.map((s) => s.x ?? 0)) + 240, y: 0 };
  put({ steps: [...steps.value, { id, name: $t("新步骤"), role: "", kind: "work", instructions: "", ...at }] });
  selected.value = { kind: "step", id };
}

function deleteSelected() {
  if (selected.value?.kind === "step") put(removeStep(props.modelValue, selected.value.id, known.value));
  if (selected.value?.kind === "edge") put(removeEdge(props.modelValue, selected.value.key));
  selected.value = null;
}

function onConnect(c: Connection) {
  put({ edges: addEdge(edges.value, { from: c.source, to: c.target, kind: "next" }) });
}

function onDragStop(e: NodeDragEvent) {
  const moved = new Map(e.nodes.map((n) => [n.id, n.position]));
  put({ steps: steps.value.map((s) => (moved.has(s.id) ? { ...s, x: Math.round(moved.get(s.id)!.x), y: Math.round(moved.get(s.id)!.y) } : s)) });
}

function tidy() {
  put({ steps: layout(steps.value, edges.value, dir.value) });
  fit();
}

function turn(d: FlowDirection) {
  dir.value = d;
  tidy();
}

function setKind(s: FlowStep, kind: StepKind) {
  patchStep(s.id, kindPatch(s, kind));
}

const picking = ref(false);
/** The selected step the inserted copies start after. */
const after = computed(() => step.value?.id);
function onInsert(o: PanelOptions) {
  put(insertPanel(props.modelValue, o, dir.value, after.value));
  fit();
}

const stepName = (id: string) => steps.value.find((s) => s.id === id)?.name ?? id;
</script>

<template>
  <div class="relative h-[max(520px,calc(100vh-380px))] supports-[height:100dvh]:h-[max(520px,calc(100dvh-380px))] overflow-hidden rounded-xl border bg-background">
    <div class="absolute left-3 top-3 z-10 flex flex-wrap items-center gap-2">
      <el-button size="small" @click="addStep"><Plus class="mr-1 size-3.5" />{{ $t("添加步骤") }}</el-button>
      <el-button size="small" @click="tidy"><Wand2 class="mr-1 size-3.5" />{{ $t("自动排列") }}</el-button>
      <el-radio-group :model-value="dir" size="small" :aria-label="$t('布局方向')" @update:model-value="(v) => turn(v as FlowDirection)">
        <el-radio-button value="LR">{{ $t("横向") }}</el-radio-button>
        <el-radio-button value="TB">{{ $t("纵向") }}</el-radio-button>
      </el-radio-group>
      <el-button size="small" @click="fit"><Maximize class="mr-1 size-3.5" />{{ $t("适配视图") }}</el-button>
      <el-button size="small" @click="picking = true"><Users class="mr-1 size-3.5" />{{ $t("插入多人会审") }}</el-button>
      <el-popover trigger="click" placement="bottom-start" :width="340">
        <template #reference>
          <el-button size="small" text><CircleHelp class="mr-1 size-3.5" />{{ $t("怎么画") }}</el-button>
        </template>
        <div class="flex flex-col gap-2 text-[13px] leading-5 text-muted-foreground">
          <span>{{ $t("点“添加步骤”加一个方框，给它选类型，岗位可以不指定。") }}</span>
          <span>{{ $t("从方框的出口圆点（横向在右边，纵向在下边）拖到另一个方框，就连上一条“然后”的箭头；点箭头可以改成“不通过退回”。") }}</span>
          <span>{{ $t("一个步骤连出几条“然后”，这几步会并行做；几条箭头指向同一步时，方框旁的汇合徽标说明它要等哪些，悬停可看各种情况。") }}</span>
          <span>{{ $t("“插入多人会审”会加上几份独立执行、审核和一个会议合并步骤；选中一个步骤再插入，就接在它后面。") }}</span>
          <span>{{ $t("要“是 / 否”这样只走一条路，就把箭头改成“条件分支”，在线上写条件。") }}</span>
          <span>{{ $t("组长拆任务时会参考这张图，遇到特殊情况可以调整，并会说明原因。") }}</span>
        </div>
      </el-popover>
    </div>
    <VueFlow
      :id="flowId"
      :nodes="nodes"
      :edges="flowEdges"
      :min-zoom="0.2"
      :max-zoom="1.6"
      :delete-key-code="null"
      @nodes-initialized="fit"
      @connect="onConnect"
      @node-drag-stop="onDragStop"
      @node-click="(e) => (selected = { kind: 'step', id: e.node.id })"
      @edge-click="(e) => (selected = { kind: 'edge', key: e.edge.id })"
      @pane-click="selected = null"
    >
      <template #node-step="p"><StepNode :data="p.data" :selected="p.selected" /></template>
      <Background :gap="18" />
      <Controls :show-interactive="false" :show-fit-view="false" position="bottom-left" />
    </VueFlow>

    <aside
      v-if="step || edge"
      class="absolute inset-y-3 right-3 z-10 flex w-[min(320px,calc(100%-1.5rem))] flex-col gap-3 overflow-y-auto rounded-xl border bg-panel p-4 shadow-lg"
    >
      <template v-if="step">
        <div class="flex items-center justify-between gap-1">
          <span class="flex-1 text-sm font-semibold">{{ $t("步骤") }}</span>
          <el-button text size="small" type="danger" @click="deleteSelected"><Trash2 class="mr-1 size-3.5" />{{ $t("删除步骤") }}</el-button>
          <el-button text size="small" :aria-label="$t('关闭')" @click="selected = null"><X class="size-4" /></el-button>
        </div>
        <Field v-slot="{ id }" :label="$t('名称')">
          <el-input :id="id" :model-value="step.name" maxlength="40" @update:model-value="(v: string) => patchStep(step!.id, { name: v })" />
        </Field>
        <Field :label="$t('类型')">
          <el-radio-group :model-value="step.kind ?? 'work'" size="small" @update:model-value="(v) => setKind(step!, v as StepKind)">
            <el-radio-button v-for="k in STEP_KINDS" :key="k.value" :value="k.value">{{ k.label }}</el-radio-button>
          </el-radio-group>
          <template #hint>{{ STEP_KINDS.find((k) => k.value === (step!.kind ?? "work"))?.hint }}</template>
        </Field>
        <Field v-if="step.kind !== 'approval' && step.kind !== 'meeting'" v-slot="{ id }" :label="$t('谁来做')" :hint="$t('不指定时由组长决定谁来做；选了岗位是建议。')">
          <el-select :id="id" :model-value="step.role ?? ''" :placeholder="$t('不指定')" @update:model-value="(v: string) => patchStep(step!.id, { role: v })">
            <el-option value="" :label="$t('不指定')" />
            <el-option v-for="r in roles" :key="r.value" :value="r.value" :label="r.label" />
          </el-select>
        </Field>
        <StepAgentFields v-if="step.kind !== 'approval' && step.kind !== 'meeting'" :step="step" :agents="agentChoices(team, step.role)" @patch="(p) => patchStep(step!.id, p)" />
        <MeetFields v-if="step.kind === 'meeting'" :step="step" :flow="modelValue" :roles="roles" @patch="(p) => patchStep(step!.id, p)" />
        <div class="flex flex-col">
          <el-checkbox :model-value="!!step.optional" @update:model-value="(v: boolean | string | number) => patchStep(step!.id, { optional: !!v })">{{ $t("可选步骤") }}</el-checkbox>
          <span class="text-xs leading-5 text-muted-foreground">{{ $t("组长按需执行，用不上可以跳过。") }}</span>
        </div>
        <Field v-slot="{ id }" :label="$t('说明和验收标准')" :hint="$t('组长拆任务时会把它写进这一步的任务里。')">
          <el-input
            :id="id"
            type="textarea"
            :rows="5"
            maxlength="2000"
            :model-value="step.instructions ?? ''"
            @update:model-value="(v: string) => patchStep(step!.id, { instructions: v })"
          />
        </Field>
      </template>
      <template v-else-if="edge">
        <div class="flex items-center justify-between gap-1">
          <span class="flex-1 text-sm font-semibold">{{ stepName(edge.from) }} → {{ stepName(edge.to) }}</span>
          <el-button text size="small" type="danger" @click="deleteSelected"><Trash2 class="mr-1 size-3.5" />{{ $t("删除连线") }}</el-button>
          <el-button text size="small" :aria-label="$t('关闭')" @click="selected = null"><X class="size-4" /></el-button>
        </div>
        <Field :label="$t('类型')">
          <el-radio-group :model-value="edge.kind ?? 'next'" size="small" @update:model-value="(v) => patchEdge(edgeKey(edge!), { kind: v as EdgeKind })">
            <el-radio-button v-for="k in EDGE_KINDS" :key="k.value" :value="k.value">{{ k.label }}</el-radio-button>
          </el-radio-group>
          <template #hint>{{ $t("“然后”：从同一步连出几条会并行做。“条件分支”：从同一步连出的几条只走一条，由组长按线上的条件判断。“不通过退回”：审查或决策没通过时，回到箭头指向的步骤返工。") }}</template>
        </Field>
        <Field v-slot="{ id }" :label="edge.kind === 'branch' ? $t('条件（必填）') : $t('线上的文字（可选）')">
          <el-input :id="id" :model-value="edge.label ?? ''" maxlength="20" :placeholder="edge.kind === 'branch' ? $t('比如：需要设计') : $t('比如：有问题')" @update:model-value="(v: string) => patchEdge(edgeKey(edge!), { label: v })" />
        </Field>
      </template>
    </aside>
    <PanelDialog v-model:open="picking" :agents="allAgents" :roles="roles" :after="step?.name" @insert="onInsert" />
  </div>
</template>
