<script setup lang="ts">
// The flow chart editor: steps are boxes, edges are arrows. Drag a box to move it, drag from its
// out dot to another box to connect them (然后); click a box or an arrow to edit it in the panel
// beside the canvas (under it on narrow windows). Several arrows out of one step run in parallel; a step several arrows lead into shows
// a join badge saying what it waits for (JoinScenarios). #93: a step may name an agent and model, be done by several
// members (多人独立); 插入多人会审 spreads copies, their reviews and a merge step into plain steps.
// The flow's delivery (its `delivery` and `ci` fields) is drawn as the last box: it follows the steps and
// cannot be moved, only taken away (`no_delivery`) and added back.
import { $t } from "@/i18n";
import "@vue-flow/core/dist/style.css";
import "@vue-flow/core/dist/theme-default.css";
import "@vue-flow/controls/dist/style.css";
import { Background } from "@vue-flow/background";
import { Controls } from "@vue-flow/controls";
import { MarkerType, VueFlow, getRectOfNodes, useVueFlow, type Connection, type Edge, type Node, type NodeDragEvent } from "@vue-flow/core";
import { CircleHelp, Maximize, Plus, Trash2, Users, Wand2, X } from "lucide-vue-next";
import { computed, nextTick, ref, useId, watch } from "vue";
import type { FlowDraft, FlowEdge, FlowEnd, FlowStep, RoleView } from "@/api/views";
import Field from "@/components/common/Field.vue";
import RadioCards from "@/components/common/RadioCards.vue";
import { FLOW_CIS, FLOW_DELIVERIES, NEW_END, NO_END, ciLabel, deliveryLabel, endLabel } from "@/lib/delivery";
import { cn } from "@/lib/utils";
import {
  BOX_KINDS,
  BOX_TONE,
  DELIVERY_BOX,
  DELIVERY_ID,
  EDGE_KINDS,
  STEP_KINDS,
  addEdge,
  deliveryPosition,
  edgeKey,
  flowDirection,
  kindLabel,
  lastSteps,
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
import { agentChoices, agentTag, copies, estimate, insertPanel, joinBadge, kindPatch, type PanelOptions } from "./panel";
import PanelDialog from "./PanelDialog.vue";
import StepAgentFields from "./StepAgentFields.vue";
import StepNode, { type StepNodeData } from "./StepNode.vue";

const props = withDefaults(
  defineProps<{
    modelValue: FlowDraft;
    roles: RoleChoice[];
    team?: RoleView[];
    /** Open with the delivery selected. */
    openDelivery?: boolean;
  }>(),
  { team: () => [] },
);
const emit = defineEmits<{ "update:modelValue": [d: FlowDraft]; end: [set: FlowEnd] }>();

/** A box (a step or DELIVERY_ID) or an arrow. */
type Selection = { kind: "step"; id: string } | { kind: "edge"; key: string } | null;
const DELIVERY: Selection = { kind: "step", id: DELIVERY_ID };
const selected = ref<Selection>(props.openDelivery ? DELIVERY : null);

const steps = computed(() => props.modelValue.steps ?? []);
const edges = computed(() => props.modelValue.edges ?? []);
/** The editor is keyed by flow, so the direction is read once from how the chart is drawn. */
const dir = ref<FlowDirection>(flowDirection(steps.value, edges.value));
const flowId = useId();
const { fitView, updateNodeInternals, viewport, dimensions, getNodes, setCenter } = useVueFlow(flowId);
/** Below this the box text cannot be read: show part of the chart instead (drag to see the rest). */
const READABLE = 0.85;
/** Fit the whole chart (never zoomed past 100%) once the moved boxes are rendered; handles are re-measured since a turn
 * moves them. A chart too big to be read whole is shown from the selected box, else from its first one. */
const fit = () =>
  nextTick(() => {
    updateNodeInternals();
    requestAnimationFrame(async () => {
      await fitView({ padding: 0.08, maxZoom: 1 });
      if (viewport.value.zoom >= READABLE || !getNodes.value.length) return;
      const box = getRectOfNodes(getNodes.value);
      const on = selected.value?.kind === "step" ? selected.value.id : null;
      const at = getNodes.value.find((n) => n.id === on);
      const { width, height } = dimensions.value;
      // Along each axis: centred when it fits, else as near the selected box as the chart's own edges allow.
      const place = (start: number, size: number, room: number, mid: number | undefined) => {
        const pad = 28 / READABLE;
        const seen = room / READABLE;
        if (size + pad * 2 <= seen) return start + size / 2;
        const lo = start - pad + seen / 2;
        return Math.min(Math.max(mid ?? lo, lo), start + size + pad - seen / 2);
      };
      const x = place(box.x, box.width, width, at && at.computedPosition.x + at.dimensions.width / 2);
      const y = place(box.y, box.height, height, at && at.computedPosition.y + at.dimensions.height / 2);
      void setCenter(x, y, { zoom: READABLE });
    });
  });

const known = computed(() => new Set(props.roles.map((r) => r.value)));
const allAgents = computed(() => agentChoices(props.team));
const joins = computed(() => new Map(joinScenarios(props.modelValue).map((j) => [j.step, joinBadge(j, stepName)])));
function cost(id: string) {
  const e = estimate(props.modelValue, id);
  return e && $t("约 {tasks} 份工作，约单人的 {times} 倍", { ...e });
}

const nodeData = (s: FlowStep): StepNodeData => ({
  name: s.name || $t("未命名"),
  who: roleLabel(s.role, props.roles),
  kind: kindLabel(s.kind),
  tone: BOX_TONE[s.kind ?? "work"],
  missing: !!s.role && !known.value.has(s.role),
  optional: !!s.optional,
  dir: dir.value,
  agent: agentTag(s, allAgents.value),
  copies: copies(s),
  join: joins.value.get(s.id),
  cost: cost(s.id),
});

const hasDelivery = computed(() => !props.modelValue.no_delivery);
/** An older server does not say no_delivery: there every flow keeps its delivery. */
const removable = computed(() => props.modelValue.no_delivery !== undefined);
const onDelivery = computed(() => hasDelivery.value && selected.value?.kind === "step" && selected.value.id === DELIVERY_ID);
const deliveryNode = () => ({
  id: DELIVERY_ID,
  type: "step",
  draggable: false,
  connectable: false,
  position: deliveryPosition(steps.value, dir.value),
  selected: onDelivery.value,
  data: { name: DELIVERY_BOX, who: "", kind: DELIVERY_BOX, tone: BOX_TONE.delivery, missing: false, optional: false, dir: dir.value, delivery: deliveryLabel(props.modelValue.delivery), ci: ciLabel(props.modelValue.ci) } satisfies StepNodeData,
});
const nodes = computed<Node[]>(() => [
  ...steps.value.map((s) => ({
    id: s.id,
    type: "step",
    position: { x: s.x ?? 0, y: s.y ?? 0 },
    selected: selected.value?.kind === "step" && selected.value.id === s.id,
    data: nodeData(s),
  })),
  ...(hasDelivery.value ? [deliveryNode()] : []),
]);

const flowEdges = computed<Edge[]>(() => {
  const regular: Edge[] = edges.value.map((e) => {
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
      labelBgStyle: { fill: "hsl(var(--panel))", fillOpacity: 0.92 },
      labelBgPadding: [6, 3],
      labelBgBorderRadius: 4,
    };
  });
  const toDelivery: Edge[] = (hasDelivery.value ? lastSteps(steps.value, edges.value) : []).map((from) => ({
    id: `${from}->${DELIVERY_ID}`,
    source: from,
    target: DELIVERY_ID,
    selectable: false,
    markerEnd: { type: MarkerType.ArrowClosed, color: "#0d9488" },
    style: { stroke: "#0d9488", strokeWidth: 1.6 },
  }));
  return [...regular, ...toDelivery];
});

const step = computed(() => (selected.value?.kind === "step" ? steps.value.find((s) => s.id === (selected.value as { id: string }).id) : undefined));
const edge = computed(() => (selected.value?.kind === "edge" ? edges.value.find((e) => edgeKey(e) === (selected.value as { key: string }).key) : undefined));
const inspecting = computed(() => Boolean(onDelivery.value || step.value || edge.value));
// The panel opening or closing (and the window) changes the canvas width.
watch(() => dimensions.value.width, (w, before) => before && w && fit());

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
  fit();
}

/** Saved like any change of the delivery: the box comes or goes with the answer. */
function addDelivery() {
  emit("end", NEW_END);
  selected.value = DELIVERY;
}
function removeDelivery() {
  emit("end", NO_END);
  selected.value = null;
}
watch(hasDelivery, fit);

function deleteSelected() {
  if (selected.value?.kind === "step") put(removeStep(props.modelValue, selected.value.id));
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

/** The arrows into the delivery are drawn, not stored: a click on one is a click on it. */
const onEdgeClick = (e: Edge) => (selected.value = e.target === DELIVERY_ID ? DELIVERY : { kind: "edge", key: e.id });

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
  <div data-flow-editor class="flex flex-col overflow-hidden rounded-xl border bg-background xl:h-[max(540px,calc(100dvh-340px))] xl:flex-row">
    <div class="flex w-full shrink-0 flex-col xl:relative xl:h-full xl:min-w-0 xl:flex-1">
      <div class="flex flex-wrap items-center gap-1.5 border-b bg-panel/70 px-3 py-2 sm:gap-2 xl:absolute xl:inset-x-3 xl:top-3 xl:z-10 xl:border-b-0 xl:bg-transparent xl:p-0">
        <el-button size="small" @click="addStep"><Plus class="mr-1 size-3.5" />{{ $t("添加步骤") }}</el-button>
        <el-button v-if="!hasDelivery" size="small" data-add-delivery @click="addDelivery"><Plus class="mr-1 size-3.5" />{{ $t("添加交付") }}</el-button>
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
            <span>{{ $t("“插入多人会审”会加上几份独立执行、审核和一个合并步骤；选中一个步骤再插入，就接在它后面。") }}</span>
            <span>{{ $t("要“是 / 否”这样只走一条路，就把箭头改成“条件分支”，在线上写条件。") }}</span>
            <span>{{ $t("组长拆分工作时会参考这张图，遇到特殊情况可以调整，并会说明原因。") }}</span>
            <span>{{ $t("最后可以有一步“交付”，点它选怎么交付、要不要等 CI；没有这一步，活干完就结束。") }}</span>
          </div>
        </el-popover>
        <div class="ml-auto hidden items-center gap-1 rounded-lg border bg-panel/90 px-2 py-1 text-[11px] backdrop-blur 2xl:flex" :aria-label="$t('步骤类型图例')">
          <span v-for="k in STEP_KINDS" :key="k.value" :class="cn('rounded px-1.5 leading-[18px]', BOX_TONE[k.value])">{{ k.label }}</span>
          <span v-if="!hasDelivery" class="px-1.5 leading-[18px] text-muted-foreground" data-no-delivery>{{ $t("没有交付：做完就结束") }}</span>
          <button
            v-else
            type="button"
            :class="cn('rounded px-1.5 font-medium leading-[18px] transition-opacity hover:opacity-80', BOX_TONE.delivery, onDelivery && 'ring-1 ring-teal-600')"
            @click="selected = DELIVERY"
          >
            {{ $t("交付：{label}", { label: endLabel(modelValue) }) }}
          </button>
        </div>
      </div>

      <div class="relative h-[280px] w-full sm:h-[340px] xl:h-full">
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
          @edge-click="(e) => onEdgeClick(e.edge)"
          @pane-click="selected = null"
        >
          <template #node-step="p"><StepNode :data="p.data" :selected="p.selected" /></template>
          <Background :gap="18" />
          <Controls :show-interactive="false" :show-fit-view="false" position="bottom-left" />
        </VueFlow>
      </div>
    </div>

    <aside
      v-if="inspecting"
      data-flow-inspector
      class="scroll-thin flex w-full shrink-0 flex-col gap-3 border-t bg-panel p-4 xl:h-full xl:w-[332px] xl:overflow-y-auto xl:overflow-x-hidden xl:overscroll-y-contain xl:border-l xl:border-t-0"
    >
      <template v-if="onDelivery">
        <div class="flex items-center gap-2">
          <span class="text-sm font-semibold">{{ DELIVERY_BOX }}</span>
          <span class="flex-1 text-xs text-muted-foreground">{{ $t("固定在最后") }}</span>
          <el-button v-if="removable" text size="small" type="danger" data-remove-delivery @click="removeDelivery"><Trash2 class="mr-1 size-3.5" />{{ $t("删除交付") }}</el-button>
          <el-button text size="small" :aria-label="$t('关闭')" @click="selected = null"><X class="size-4" /></el-button>
        </div>
        <Field :label="$t('类型')">
          <el-radio-group model-value="delivery" size="small" class="[&_.el-radio-button__inner]:!px-2.5">
            <el-radio-button v-for="k in BOX_KINDS" :key="k.value" :value="k.value" :disabled="k.value !== 'delivery'">{{ k.label }}</el-radio-button>
          </el-radio-group>
        </Field>
        <p class="rounded-lg border border-teal-500/30 bg-teal-500/[0.06] px-3 py-2 text-xs leading-5">{{ $t("任务按这一步交付，组长不能改也不能跳过；其他步骤仍是给组长的参考。") }}</p>
        <div class="flex flex-col gap-1.5">
          <span class="text-[13px] font-medium">{{ $t("交付方式") }}</span>
          <RadioCards :options="FLOW_DELIVERIES" :value="modelValue.delivery" :label="$t('交付方式')" @change="(delivery) => emit('end', { delivery })" />
        </div>
        <div v-if="modelValue.ci" class="flex flex-col gap-1.5">
          <span class="text-[13px] font-medium">{{ $t("检查（CI）") }}</span>
          <span class="text-xs leading-5 text-muted-foreground">{{ $t("由组长照做，平台不拦合并。") }}</span>
          <RadioCards :options="FLOW_CIS" :value="modelValue.ci" :label="$t('检查（CI）')" @change="(ci) => emit('end', { ci })" />
        </div>
      </template>

      <template v-else-if="step">
        <div class="flex items-center justify-between gap-1">
          <span class="flex-1 text-sm font-semibold">{{ $t("步骤") }}</span>
          <el-button text size="small" type="danger" @click="deleteSelected"><Trash2 class="mr-1 size-3.5" />{{ $t("删除步骤") }}</el-button>
          <el-button text size="small" :aria-label="$t('关闭')" @click="selected = null"><X class="size-4" /></el-button>
        </div>
        <Field v-slot="{ id }" :label="$t('名称')">
          <el-input :id="id" :model-value="step.name" maxlength="40" @update:model-value="(v: string) => patchStep(step!.id, { name: v })" />
        </Field>
        <Field :label="$t('类型')">
          <el-radio-group :model-value="step.kind ?? 'work'" size="small" class="[&_.el-radio-button__inner]:!px-2.5" @update:model-value="(v) => setKind(step!, v as StepKind)">
            <el-radio-button v-for="k in BOX_KINDS" :key="k.value" :value="k.value" :disabled="k.value === 'delivery'">{{ k.label }}</el-radio-button>
          </el-radio-group>
          <template #hint>{{ STEP_KINDS.find((k) => k.value === (step!.kind ?? "work"))?.hint }}</template>
        </Field>
        <Field v-if="step.kind !== 'approval'" v-slot="{ id }" :label="$t('谁来做')" :hint="$t('不指定时由组长决定谁来做；选了岗位是建议。')">
          <el-select :id="id" :model-value="step.role ?? ''" :placeholder="$t('不指定')" @update:model-value="(v: string) => patchStep(step!.id, { role: v })">
            <el-option value="" :label="$t('不指定')" />
            <el-option v-for="r in roles" :key="r.value" :value="r.value" :label="r.label" />
          </el-select>
        </Field>
        <StepAgentFields v-if="step.kind !== 'approval'" :step="step" :agents="agentChoices(team, step.role)" @patch="(p) => patchStep(step!.id, p)" />
        <div class="flex flex-col">
          <el-checkbox :model-value="!!step.optional" @update:model-value="(v: boolean | string | number) => patchStep(step!.id, { optional: !!v })">{{ $t("可选步骤") }}</el-checkbox>
          <span class="text-xs leading-5 text-muted-foreground">{{ $t("组长按需执行，用不上可以跳过。") }}</span>
        </div>
        <Field v-slot="{ id }" :label="$t('说明和验收标准')" :hint="$t('组长拆分工作时会把它写进这一步的说明里。')">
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

<style>
.dark .vue-flow__controls-button { background: hsl(var(--panel)); border-color: hsl(var(--border)); fill: currentColor; color: hsl(var(--foreground)); }
.dark .vue-flow__controls-button:hover { background: hsl(var(--raised)); }
</style>
