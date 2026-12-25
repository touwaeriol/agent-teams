<script setup lang="ts">
// The flow chart editor: steps are boxes, edges are arrows, plus one fixed non-deletable「交付」step at the very end.
// Clicking the「交付」step lets the user choose the flow's delivery mode in the right-hand property panel.
import { $t } from "@/i18n";
import "@vue-flow/core/dist/style.css";
import "@vue-flow/core/dist/theme-default.css";
import "@vue-flow/controls/dist/style.css";
import { Background } from "@vue-flow/background";
import { Controls } from "@vue-flow/controls";
import { MarkerType, VueFlow, getRectOfNodes, useVueFlow, type Connection, type Edge, type Node, type NodeDragEvent } from "@vue-flow/core";
import { CircleHelp, Maximize, Plus, Trash2, Users, Wand2, X } from "lucide-vue-next";
import { computed, nextTick, ref, useId, watch } from "vue";
import type { FlowDraft, FlowEdge, FlowStep, RoleView } from "@/api/views";
import Field from "@/components/common/Field.vue";
import { DELIVERY, type Delivery } from "@/design/plan";
import { DELIVERY_ORDER } from "@/design/settings/state";
import { cn } from "@/lib/utils";
import {
  ALL_STEP_KINDS,
  DELIVERY_STEP_ID,
  EDGE_KINDS,
  STEP_KINDS,
  STEP_TONE,
  addEdge,
  deliveryPosition,
  edgeKey,
  flowDirection,
  kindLabel,
  layout,
  newStepId,
  removeEdge,
  removeStep,
  roleLabel,
  terminalStepIds,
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
    delivery?: Delivery;
    projectDefaultLabel?: string;
    initialSelectDelivery?: boolean;
  }>(),
  { team: () => [], delivery: "follow", projectDefaultLabel: "", initialSelectDelivery: false },
);
const emit = defineEmits<{ "update:modelValue": [d: FlowDraft]; "update:delivery": [v: Delivery] }>();

type Selection = { kind: "step"; id: string } | { kind: "delivery" } | { kind: "edge"; key: string } | null;
const selected = ref<Selection>(props.initialSelectDelivery ? { kind: "delivery" } : null);
watch(
  () => props.initialSelectDelivery,
  (on) => {
    if (on) selected.value = { kind: "delivery" };
  },
);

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
      const on = selected.value?.kind === "delivery" ? DELIVERY_STEP_ID : selected.value?.kind === "step" ? selected.value.id : null;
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
  return e && $t("约 {tasks} 个任务，约单人的 {times} 倍", { ...e });
}

const deliveryText = computed(() => DELIVERY[props.delivery ?? "follow"].label);

const nodeData = (s: FlowStep): StepNodeData => ({
  name: s.name || $t("未命名"),
  who: roleLabel(s.role, props.roles),
  kind: kindLabel(s.kind),
  tone: STEP_TONE[s.kind ?? "work"] ?? "",
  missing: !!s.role && !known.value.has(s.role),
  optional: !!s.optional,
  dir: dir.value,
  agent: agentTag(s, allAgents.value),
  copies: copies(s),
  join: joins.value.get(s.id),
  cost: cost(s.id),
});

const nodes = computed<Node[]>(() => [
  ...steps.value.map((s) => ({
    id: s.id,
    type: "step",
    position: { x: s.x ?? 0, y: s.y ?? 0 },
    selected: selected.value?.kind === "step" && selected.value.id === s.id,
    data: nodeData(s),
  })),
  {
    id: DELIVERY_STEP_ID,
    type: "step",
    draggable: false,
    position: deliveryPosition(steps.value, dir.value),
    selected: selected.value?.kind === "delivery",
    data: {
      name: "交付",
      who: "",
      kind: "交付",
      tone: STEP_TONE.delivery,
      missing: false,
      optional: false,
      dir: dir.value,
      isDelivery: true,
      deliveryLabel: deliveryText.value,
    } satisfies StepNodeData,
  },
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
  const endArrows: Edge[] = terminalStepIds(steps.value, edges.value).map((from) => ({
    id: `${from}->${DELIVERY_STEP_ID}:delivery`,
    source: from,
    target: DELIVERY_STEP_ID,
    type: "default",
    selectable: false,
    animated: false,
    markerEnd: { type: MarkerType.ArrowClosed, color: "#0d9488" },
    style: { stroke: "#0d9488", strokeWidth: 1.6 },
  }));
  return [...regular, ...endArrows];
});

const isDeliverySelected = computed(() => selected.value?.kind === "delivery");
const step = computed(() => (selected.value?.kind === "step" ? steps.value.find((s) => s.id === (selected.value as { id: string }).id) : undefined));
const edge = computed(() => (selected.value?.kind === "edge" ? edges.value.find((e) => edgeKey(e) === (selected.value as { key: string }).key) : undefined));
const hasInspector = computed(() => Boolean(isDeliverySelected.value || step.value || edge.value));
watch(hasInspector, () => {
  setTimeout(fit, 120); // after the canvas has its new width
});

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
  if (edgeKey(changed) !== key && edges.value.some((e) => edgeKey(e) === edgeKey(changed))) return;
  put({ edges: edges.value.map((e) => (edgeKey(e) === key ? changed : e)) });
  selected.value = { kind: "edge", key: edgeKey(changed) };
}

/** A new step goes after the last regular one along the reading direction; 交付 shifts after it automatically. */
function addStep() {
  const id = newStepId(steps.value);
  const at = dir.value === "TB" ? { x: 0, y: Math.max(-120, ...steps.value.map((s) => s.y ?? 0)) + 120 } : { x: Math.max(-240, ...steps.value.map((s) => s.x ?? 0)) + 240, y: 0 };
  put({ steps: [...steps.value, { id, name: $t("新步骤"), role: "", kind: "work", instructions: "", ...at }] });
  selected.value = { kind: "step", id };
  fit();
}

function deleteSelected() {
  if (selected.value?.kind === "delivery") return;
  if (selected.value?.kind === "step") put(removeStep(props.modelValue, selected.value.id));
  if (selected.value?.kind === "edge") put(removeEdge(props.modelValue, selected.value.key));
  selected.value = null;
}

function onConnect(c: Connection) {
  if (c.source === DELIVERY_STEP_ID || c.target === DELIVERY_STEP_ID) return;
  put({ edges: addEdge(edges.value, { from: c.source, to: c.target, kind: "next" }) });
}

function onDragStop(e: NodeDragEvent) {
  const moved = new Map(e.nodes.filter((n) => n.id !== DELIVERY_STEP_ID).map((n) => [n.id, n.position]));
  if (!moved.size) return;
  put({ steps: steps.value.map((s) => (moved.has(s.id) ? { ...s, x: Math.round(moved.get(s.id)!.x), y: Math.round(moved.get(s.id)!.y) } : s)) });
}

function onNodeClick(id: string) {
  selected.value = id === DELIVERY_STEP_ID ? { kind: "delivery" } : { kind: "step", id };
}

function onEdgeClick(id: string) {
  if (id.endsWith(`->${DELIVERY_STEP_ID}:delivery`)) {
    selected.value = { kind: "delivery" };
    return;
  }
  selected.value = { kind: "edge", key: id };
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

function deliveryHint(v: Delivery): string {
  if (v === "follow") {
    return props.projectDefaultLabel ? `现在项目默认是：${props.projectDefaultLabel}` : "按各个项目设置里的“项目默认”方式交付";
  }
  return DELIVERY[v].hint;
}

const picking = ref(false);
/** The selected regular step the inserted copies start after. */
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
            <span>每个流程最后固定有一个“交付”步骤，点它可设置任务做完后怎么交付（由平台执行，不能删除）。</span>
          </div>
        </el-popover>
        <div class="ml-auto hidden items-center gap-1 rounded-lg border bg-panel/90 px-2 py-1 text-[11px] backdrop-blur 2xl:flex" aria-label="步骤类型图例">
          <span v-for="k in STEP_KINDS" :key="k.value" :class="cn('rounded px-1.5 leading-[18px]', STEP_TONE[k.value])">{{ k.label }}</span>
          <button
            type="button"
            :class="cn('rounded px-1.5 font-medium leading-[18px] transition-opacity hover:opacity-80', STEP_TONE.delivery, isDeliverySelected && 'ring-1 ring-teal-600')"
            @click="selected = { kind: 'delivery' }"
          >
            交付：{{ deliveryText }}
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
          @node-click="(e) => onNodeClick(e.node.id)"
          @edge-click="(e) => onEdgeClick(e.edge.id)"
          @pane-click="selected = null"
        >
          <template #node-step="p"><StepNode :data="p.data" :selected="p.selected" /></template>
          <Background :gap="18" />
          <Controls :show-interactive="false" :show-fit-view="false" position="bottom-left" />
        </VueFlow>
      </div>
    </div>

    <aside
      v-if="hasInspector"
      data-flow-inspector
      class="scroll-thin flex w-full shrink-0 flex-col gap-3 border-t bg-panel p-4 xl:h-full xl:w-[332px] xl:overflow-y-auto xl:overflow-x-hidden xl:overscroll-y-contain xl:border-l xl:border-t-0"
    >
      <template v-if="isDeliverySelected">
        <div class="flex items-center justify-between gap-2">
          <div class="flex min-w-0 items-center gap-1.5">
            <span class="text-sm font-semibold">交付</span>
            <span :class="cn('rounded px-1.5 text-[11px] font-medium leading-[18px]', STEP_TONE.delivery)">交付</span>
          </div>
          <span class="ml-auto text-xs text-muted-foreground">固定在最后，不能删</span>
          <el-button text size="small" :aria-label="$t('关闭')" @click="selected = null"><X class="size-4" /></el-button>
        </div>
        <Field :label="$t('类型')">
          <el-radio-group model-value="delivery" size="small" class="[&_.el-radio-button__inner]:!px-2.5">
            <el-radio-button v-for="k in ALL_STEP_KINDS" :key="k.value" :value="k.value" :disabled="k.value !== 'delivery'">{{ k.label }}</el-radio-button>
          </el-radio-group>
        </Field>
        <p class="rounded-lg border border-teal-500/30 bg-teal-500/[0.06] px-3 py-2 text-xs leading-5 text-foreground/90">
          这一步由平台执行，组长不能跳过；其他步骤仍是给组长的参考。
        </p>
        <div class="flex flex-col gap-1.5" role="radiogroup" aria-label="交付方式">
          <span class="text-[13px] font-medium">交付方式</span>
          <button
            v-for="v in DELIVERY_ORDER"
            :key="v"
            type="button"
            role="radio"
            :aria-checked="delivery === v"
            :data-delivery-option="v"
            :class="
              cn(
                'flex items-start gap-2.5 rounded-lg border px-3 py-2 text-left text-[13px] transition-colors',
                delivery === v ? 'border-foreground bg-background' : 'border-border bg-background hover:bg-raised',
              )
            "
            @click="emit('update:delivery', v)"
          >
            <span
              :class="
                cn(
                  'mt-0.5 flex size-4 shrink-0 items-center justify-center rounded-full border',
                  delivery === v ? 'border-foreground bg-foreground' : 'border-muted-foreground/50',
                )
              "
            >
              <span v-if="delivery === v" class="size-1.5 rounded-full bg-background" />
            </span>
            <span class="flex min-w-0 flex-1 flex-col gap-0.5">
              <span class="font-medium leading-5">{{ DELIVERY[v].label }}</span>
              <span class="text-xs leading-4 text-muted-foreground">{{ deliveryHint(v) }}</span>
            </span>
          </button>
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
            <el-radio-button v-for="k in ALL_STEP_KINDS" :key="k.value" :value="k.value" :disabled="k.value === 'delivery'">{{ k.label }}</el-radio-button>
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

<style>
.dark .vue-flow__controls-button { background: hsl(var(--panel)); border-color: hsl(var(--border)); fill: currentColor; color: hsl(var(--foreground)); }
.dark .vue-flow__controls-button:hover { background: hsl(var(--raised)); }
</style>
