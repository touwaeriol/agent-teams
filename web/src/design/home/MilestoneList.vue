<script setup lang="ts">
// Cross-block component MilestoneList.vue (used on 项目首页 Overview.vue and in 统筹右侧面板):
// handles ready milestones (expandable into structured task rows + uncategorized tasks + lightweight filters),
// inline milestone editing (?edit=1 or 编辑), draft confirmation (?plan=draft), initial splitting (?plan=splitting),
// and legacy projects without milestones yet (?plan=none, grouped by phase with 让统筹整理里程碑).
import { ArrowDown, ArrowUp, Check, ChevronDown, Flag, GripVertical, Plus, Trash2 } from "lucide-vue-next";
import { computed, nextTick, reactive, ref, watch } from "vue";
import { useRoute, useRouter } from "vue-router";
import { useOverview, useWaiting } from "@/api/queries";
import type { QuestionView, ThreadView } from "@/api/views";
import Spin from "@/components/app/Spin.vue";
import { useDragSort } from "@/lib/dragSort";
import { threadPhase } from "@/lib/phase";
import { INK } from "@/lib/present";
import { groupThreads } from "@/lib/threadList";
import { toast } from "@/lib/toast";
import { cn } from "@/lib/utils";
import TaskProgressRow from "./TaskProgressRow.vue";
import {
  applyDraftRows,
  countForFilter,
  getProjectPlan,
  makeDraftRows,
  matchesTaskFilter,
  resolvePlanState,
  suggestedMilestones,
  TASK_FILTERS,
  type MilestoneDraftRow,
  type TaskFilter,
} from "./state";

const props = defineProps<{
  pid: string;
  threads: ThreadView[];
  compact?: boolean;
}>();

const emit = defineEmits<{
  open: [no: number];
  edit: [];
}>();

const route = useRoute();
const router = useRouter();
const overview = useOverview(() => props.pid);
const waiting = useWaiting(() => props.pid);

const plan = computed(() => getProjectPlan(props.pid));
const effectiveState = computed(() => resolvePlanState(route.query.plan, plan.value.state));

// Waiting questions by thread_no (for derived status & blocker lines).
const waitingMap = computed(() => {
  const qs = waiting.data.value?.questions ?? overview.data.value?.waiting.questions ?? [];
  const map = new Map<number, QuestionView>();
  for (const q of qs) {
    if (q.status === "open" && q.audience === "user" && q.thread_no != null && !map.has(q.thread_no)) {
      map.set(q.thread_no, q);
    }
  }
  return map;
});

// Deliverable counts per thread from overview.recent_deliverables (supplements thread.counts.deliverables).
const deliverableCounts = computed(() => {
  const list = overview.data.value?.recent_deliverables ?? [];
  const map = new Map<number, number>();
  for (const d of list) {
    if (d.thread_no != null && !(d.detail?.hosted && d.detail?.render === "image")) {
      map.set(d.thread_no, (map.get(d.thread_no) ?? 0) + 1);
    }
  }
  return map;
});

const liveThreads = computed(() => props.threads.filter((t) => t.status !== "archived"));
const threadByNo = computed(() => new Map<number, ThreadView>(liveThreads.value.map((t) => [t.no, t])));

const filter = ref<TaskFilter>("all");

// Expanded state per milestone id; active milestones start expanded.
const expanded = reactive<Record<string, boolean>>({});
watch(
  () => [props.pid, plan.value.milestones.map((m) => `${m.id}:${m.status}`).join(",")] as const,
  () => {
    for (const m of plan.value.milestones) {
      if (expanded[m.id] === undefined) expanded[m.id] = m.status === "active";
    }
  },
  { immediate: true },
);

interface MilestoneEntry {
  id: string;
  title: string;
  done_when: string;
  status: "done" | "active" | "todo" | "uncategorized";
  done_at?: string;
  allThreads: ThreadView[];
  shownThreads: ThreadView[];
  doneCount: number;
}

const milestoneEntries = computed<MilestoneEntry[]>(() => {
  const claimed = new Set<number>();
  const rows: MilestoneEntry[] = plan.value.milestones.map((m) => {
    const all: ThreadView[] = [];
    for (const no of m.threads) {
      claimed.add(no);
      const t = threadByNo.value.get(no);
      if (t) all.push(t);
    }
    const doneCount = all.filter((t) => {
      const id = threadPhase(t, waitingMap.value).id;
      return id === "done" || id === "finished" || id === "resolved";
    }).length;
    const shown = all.filter((t) => matchesTaskFilter(t, filter.value, waitingMap.value));
    return {
      id: m.id,
      title: m.title,
      done_when: m.done_when,
      status: m.status,
      done_at: m.done_at,
      allThreads: all,
      shownThreads: shown,
      doneCount,
    };
  });

  const uncategorized = liveThreads.value.filter((t) => !claimed.has(t.no));
  if (uncategorized.length > 0) {
    const doneCount = uncategorized.filter((t) => {
      const id = threadPhase(t, waitingMap.value).id;
      return id === "done" || id === "finished" || id === "resolved";
    }).length;
    const shown = uncategorized.filter((t) => matchesTaskFilter(t, filter.value, waitingMap.value));
    rows.push({
      id: "__uncategorized__",
      title: "没归到里程碑的任务",
      done_when: "",
      status: "uncategorized",
      allThreads: uncategorized,
      shownThreads: shown,
      doneCount,
    });
  }
  return rows;
});

function isRowOpen(entry: MilestoneEntry): boolean {
  if (filter.value !== "all") return entry.shownThreads.length > 0;
  return Boolean(expanded[entry.id]);
}

function toggleMilestone(id: string) {
  expanded[id] = !expanded[id];
}

function segmentColor(t: ThreadView): string | undefined {
  const p = threadPhase(t, waitingMap.value);
  if (p.id === "done" || p.id === "finished" || p.id === "resolved") return INK.done;
  if (p.id === "acceptance") return INK.review;
  if (p.group === "waiting") return INK.wait;
  if (p.id === "failed") return INK.bad;
  if (p.group === "active" && p.mark === "working") return INK.doing;
  return undefined;
}

const STATUS_BADGE: Record<MilestoneEntry["status"], { label: string; cls: string }> = {
  done: { label: "已完成", cls: "bg-ok/12 text-[#2E7D4F] dark:text-ok" },
  active: { label: "进行中", cls: "bg-info/12 text-[#2F6FDB] dark:text-info" },
  todo: { label: "未开始", cls: "bg-raised text-muted-foreground" },
  uncategorized: { label: "未归类", cls: "bg-raised text-muted-foreground" },
};

// Grouped tasks for `plan.state === "none"`.
const groupedTasks = computed(() => {
  const filtered = liveThreads.value.filter((t) => matchesTaskFilter(t, filter.value, waitingMap.value));
  return groupThreads(filtered, waitingMap.value);
});

// Editing & Draft Confirmation state
const localEditing = ref(false);
const isEditing = computed(() => route.query.edit === "1" || localEditing.value);
const draftRows = ref<MilestoneDraftRow[]>([]);
const editorBox = ref<HTMLElement | null>(null);

function resetDraftRows() {
  draftRows.value = makeDraftRows(plan.value.milestones);
}

watch(
  () => [props.pid, effectiveState.value, isEditing.value] as const,
  ([, st, ed]) => {
    if (st === "draft" || ed) resetDraftRows();
  },
  { immediate: true },
);

function startEdit() {
  emit("edit");
  resetDraftRows();
  localEditing.value = true;
}

function clearQueryKeys(keysToRemove: string[]) {
  const nextQuery = { ...route.query };
  let changed = false;
  for (const k of keysToRemove) {
    if (k in nextQuery) {
      delete nextQuery[k];
      changed = true;
    }
  }
  if (changed) void router.replace({ query: nextQuery });
}

function cancelEdit() {
  localEditing.value = false;
  clearQueryKeys(["edit"]);
}

function moveRow(index: number, delta: number) {
  const target = index + delta;
  if (target < 0 || target >= draftRows.value.length) return;
  const copy = [...draftRows.value];
  const [picked] = copy.splice(index, 1);
  copy.splice(target, 0, picked);
  draftRows.value = copy;
}

function removeRow(index: number) {
  draftRows.value = draftRows.value.filter((_, i) => i !== index);
}

async function addRow() {
  draftRows.value = [...draftRows.value, { key: `new-${Date.now()}-${draftRows.value.length}`, title: "", done_when: "" }];
  await nextTick();
  const inputs = editorBox.value?.querySelectorAll<HTMLInputElement>("input[data-ms-title]");
  inputs?.[inputs.length - 1]?.focus({ preventScroll: true });
}

const sorter = useDragSort({
  enabled: () => draftRows.value.length > 1,
  onDrop: (_group, orderedKeys) => {
    const byKey = new Map(draftRows.value.map((r) => [r.key, r]));
    draftRows.value = orderedKeys.map((k) => byKey.get(k)).filter((r): r is MilestoneDraftRow => Boolean(r));
  },
});

const shownDraftRows = computed(() => sorter.order("milestones", draftRows.value.map((r) => ({ ...r, id: r.key }))));

function onHandleKey(e: KeyboardEvent, index: number) {
  if (e.key === "ArrowUp") {
    e.preventDefault();
    moveRow(index, -1);
  } else if (e.key === "ArrowDown") {
    e.preventDefault();
    moveRow(index, 1);
  }
}

function saveEdit() {
  if (!draftRows.value.some((r) => r.title.trim().length > 0)) {
    toast.warning("至少保留一个里程碑");
    return;
  }
  applyDraftRows(plan.value, draftRows.value);
  for (const m of plan.value.milestones) {
    if (m.status === "active") expanded[m.id] = true;
  }
  localEditing.value = false;
  clearQueryKeys(["edit"]);
  toast.success("里程碑已保存");
}

function confirmDraft() {
  if (!draftRows.value.some((r) => r.title.trim().length > 0)) {
    toast.warning("至少保留一个里程碑");
    return;
  }
  applyDraftRows(plan.value, draftRows.value);
  plan.value.state = "ready";
  for (const m of plan.value.milestones) {
    if (m.status === "active") expanded[m.id] = true;
  }
  clearQueryKeys(["plan", "edit"]);
  toast.success("里程碑已确认，统筹开始按计划推进");
}

function discussDraft() {
  void router.push(`/projects/${props.pid}`);
}

/** The coordinator's proposal, waiting for the user to confirm. */
function propose() {
  if (plan.value.milestones.length === 0) plan.value.milestones = suggestedMilestones(props.pid);
  plan.value.state = "draft";
  resetDraftRows();
}

function previewDraft() {
  propose();
  void router.replace({ query: { ...route.query, plan: "draft" } });
}

const proposing = ref(false);
async function askCoordinatorForPlan() {
  proposing.value = true;
  await new Promise((done) => setTimeout(done, 1200));
  proposing.value = false;
  propose();
  if (route.query.plan) {
    void router.replace({ query: { ...route.query, plan: "draft" } });
  }
  toast.success("统筹已按现有任务整理出里程碑草稿，请确认");
}

const BTN_ICON = "flex size-7 shrink-0 items-center justify-center rounded-md text-muted-foreground hover:bg-raised hover:text-foreground disabled:pointer-events-none disabled:opacity-35";
const chipClass = (on: boolean) =>
  cn(
    "inline-flex h-[26px] items-center rounded-full border px-2.5 text-xs transition-colors",
    on ? "border-foreground/30 bg-foreground text-background font-medium" : "border-border bg-panel text-muted-foreground hover:bg-raised hover:text-foreground",
  );
</script>

<template>
  <!-- 1. Just created: Coordinator is still splitting the goal into milestones -->
  <section v-if="effectiveState === 'splitting'" class="flex flex-col gap-2.5" data-milestone-splitting>
    <h2 class="text-[14px] font-semibold">里程碑</h2>
    <div class="flex flex-col gap-3 rounded-xl border bg-panel p-4">
      <div class="flex items-center gap-2.5">
        <Spin :color="INK.doing" :size="16" />
        <span class="text-[14px] font-semibold">统筹正在按你的目标拆里程碑</span>
      </div>
      <p class="text-[13px] leading-5 text-muted-foreground">
        拆好后会出现在这里，并推送给你确认。这期间可以离开，也可以在底部继续跟统筹补充要求。
      </p>
      <div class="flex flex-wrap items-center gap-2">
        <el-button size="small" @click="router.push(`/projects/${pid}`)">看统筹在做什么</el-button>
        <el-button size="small" text @click="previewDraft">看拆好以后</el-button>
      </div>
    </div>
  </section>

  <!-- 2. Draft confirmation (plan.state = 'draft') OR Milestone Editor (?edit=1 / 编辑) -->
  <section v-else-if="effectiveState === 'draft' || isEditing" ref="editorBox" class="flex flex-col gap-2.5" :data-milestone-editor="effectiveState === 'draft' ? 'draft' : 'edit'">
    <div class="flex flex-wrap items-center gap-2">
      <h2 class="text-[14px] font-semibold">{{ effectiveState === "draft" ? "确认里程碑" : "编辑里程碑" }}</h2>
      <span
        v-if="effectiveState === 'draft'"
        class="inline-flex items-center rounded-full bg-warn/15 px-2 py-0.5 text-xs font-medium text-[#C2570C] dark:text-warn"
      >
        等你确认
      </span>
    </div>
    <p v-if="effectiveState === 'draft'" class="text-[13px] leading-5 text-muted-foreground">
      统筹按项目目标拆好了里程碑。名称、完成标准和顺序可以直接改。
    </p>

    <div class="divide-y rounded-xl border bg-panel" data-drag-group="milestones">
      <div
        v-for="(row, idx) in shownDraftRows"
        :key="row.key"
        :data-drag-id="row.key"
        :class="cn('flex items-start gap-2 p-3', sorter.dragging.value === row.key && 'z-10 bg-panel shadow-md ring-1 ring-ring')"
        data-milestone-edit-row
      >
        <button
          type="button"
          class="mt-1.5 flex size-6 shrink-0 cursor-grab touch-none select-none items-center justify-center rounded text-muted-foreground hover:bg-raised hover:text-foreground active:cursor-grabbing disabled:cursor-default disabled:opacity-35"
          :disabled="draftRows.length < 2"
          :aria-label="`拖动排序里程碑 ${idx + 1}`"
          title="拖动排序（或用右侧上下按钮）"
          @pointerdown="(e: PointerEvent) => sorter.press(e, 'milestones', row.key, draftRows.map((r) => r.key))"
          @keydown="(e: KeyboardEvent) => onHandleKey(e, idx)"
        >
          <GripVertical class="size-4" :stroke-width="1.8" />
        </button>
        <div class="flex min-w-0 flex-1 flex-col gap-2">
          <input
            v-model="draftRows[draftRows.findIndex((r) => r.key === row.key)].title"
            type="text"
            data-ms-title
            aria-label="里程碑名称"
            placeholder="里程碑名称，例如：能建项目、能开工"
            class="h-9 w-full rounded-[8px] border border-input bg-well px-3 text-[13.5px] font-medium text-foreground outline-none transition-colors focus:border-foreground/50"
          />
          <input
            v-model="draftRows[draftRows.findIndex((r) => r.key === row.key)].done_when"
            type="text"
            aria-label="完成标准"
            placeholder="做到什么算完成，例如：从新建项目到第一次分派不用离开网页"
            class="h-9 w-full rounded-[8px] border border-input bg-well px-3 text-xs text-foreground outline-none transition-colors placeholder:text-muted-foreground/75 focus:border-foreground/50"
          />
        </div>
        <div class="mt-0.5 flex shrink-0 items-center gap-0.5">
          <button type="button" :class="BTN_ICON" :disabled="idx === 0" aria-label="上移" title="上移" @click="moveRow(draftRows.findIndex((r) => r.key === row.key), -1)">
            <ArrowUp class="size-3.5" :stroke-width="1.9" />
          </button>
          <button
            type="button"
            :class="BTN_ICON"
            :disabled="idx === shownDraftRows.length - 1"
            aria-label="下移"
            title="下移"
            @click="moveRow(draftRows.findIndex((r) => r.key === row.key), 1)"
          >
            <ArrowDown class="size-3.5" :stroke-width="1.9" />
          </button>
          <button type="button" :class="cn(BTN_ICON, 'hover:text-destructive')" aria-label="删除" title="删除" @click="removeRow(draftRows.findIndex((r) => r.key === row.key))">
            <Trash2 class="size-3.5" :stroke-width="1.8" />
          </button>
        </div>
      </div>
      <p v-if="shownDraftRows.length === 0" class="p-4 text-center text-xs text-muted-foreground">还没有里程碑，点「加一个」添加。</p>
    </div>

    <!-- Sticks above the message box, so saving is in view however long the list is. -->
    <div class="sticky bottom-0 z-[5] -mx-1 flex flex-wrap items-center gap-2 bg-background px-1 py-2.5" data-milestone-actions>
      <template v-if="effectiveState === 'draft'">
        <el-button type="primary" size="small" @click="confirmDraft">按这个开始</el-button>
        <el-button size="small" @click="discussDraft">和统筹商量</el-button>
        <el-button size="small" @click="addRow"><Plus class="size-3.5" /> 加一个</el-button>
      </template>
      <template v-else>
        <el-button type="primary" size="small" @click="saveEdit">保存</el-button>
        <el-button size="small" @click="cancelEdit">取消</el-button>
        <el-button size="small" @click="addRow"><Plus class="size-3.5" /> 加一个</el-button>
      </template>
    </div>
    <p v-if="effectiveState !== 'draft'" class="text-xs text-muted-foreground">删掉的里程碑，任务会留在「没归到里程碑的任务」里。</p>
  </section>

  <!-- 3. Legacy project without milestones (plan.state = 'none'): tasks grouped by status -->
  <section v-else-if="effectiveState === 'none'" class="flex flex-col gap-2.5" data-milestone-none>
    <div class="flex flex-wrap items-center justify-between gap-2">
      <h2 class="text-[14px] font-semibold">任务</h2>
      <el-button size="small" :loading="proposing" @click="askCoordinatorForPlan">
        <Flag v-if="!proposing" class="size-3.5" :stroke-width="1.8" /> 让统筹整理里程碑
      </el-button>
    </div>
    <div v-if="liveThreads.length > 0" role="group" aria-label="按状态筛选" class="scroll-thin flex gap-1.5 single:-mx-4 single:max-w-[100vw] single:overflow-x-auto single:px-4 single:[&>*]:shrink-0">
      <button v-for="f in TASK_FILTERS" :key="f.id" type="button" :aria-pressed="filter === f.id" :class="chipClass(filter === f.id)" @click="filter = f.id">
        {{ f.label }} {{ countForFilter(liveThreads, f.id, waitingMap) }}
      </button>
    </div>
    <p v-if="liveThreads.length === 0" class="rounded-xl border border-dashed bg-panel/50 p-6 text-center text-[13px] text-muted-foreground">
      这里还没有任务。可以在底部直接跟统筹说要做什么。
    </p>
    <p v-else-if="groupedTasks.length === 0" class="rounded-xl border border-dashed bg-panel/50 p-6 text-center text-[13px] text-muted-foreground">
      没有符合当前筛选的任务。
    </p>
    <div v-else class="divide-y overflow-hidden rounded-xl border bg-panel">
      <div v-for="group in groupedTasks" :key="group.id" class="flex flex-col">
        <div class="bg-raised/45 px-3.5 py-1.5 text-xs font-medium text-muted-foreground">{{ group.label }} · {{ group.items.length }}</div>
        <div class="divide-y divide-border/60">
          <TaskProgressRow
            v-for="t in group.items"
            :key="t.id"
            :pid="pid"
            :thread="t"
            :waiting-map="waitingMap"
            :extra-deliverables="deliverableCounts.get(t.no) ?? 0"
            :compact="compact"
            @open="(no) => emit('open', no)"
          />
        </div>
      </div>
    </div>
  </section>

  <!-- 4. Confirmed milestones (plan.state = 'ready') -->
  <section v-else class="flex flex-col gap-2.5" data-milestone-list>
    <div class="flex flex-wrap items-center justify-between gap-2">
      <div class="flex items-center gap-2">
        <h2 class="text-[14px] font-semibold">里程碑</h2>
        <button
          type="button"
          class="rounded-md px-2 py-0.5 text-xs font-medium text-muted-foreground transition-colors hover:bg-raised hover:text-foreground"
          @click="startEdit"
        >
          编辑
        </button>
      </div>
      <div v-if="liveThreads.length > 0" role="group" aria-label="按状态筛选" class="scroll-thin flex flex-wrap gap-1 single:-mx-4 single:w-[100vw] single:flex-nowrap single:overflow-x-auto single:px-4 single:[&>*]:shrink-0">
        <button v-for="f in TASK_FILTERS" :key="f.id" type="button" :aria-pressed="filter === f.id" :class="chipClass(filter === f.id)" @click="filter = f.id">
          {{ f.label }} {{ countForFilter(liveThreads, f.id, waitingMap) }}
        </button>
      </div>
    </div>

    <div class="divide-y overflow-hidden rounded-xl border bg-panel">
      <div v-for="m in milestoneEntries" :key="m.id" class="flex flex-col" :data-milestone-id="m.id">
        <button
          type="button"
          :aria-expanded="isRowOpen(m)"
          class="flex w-full items-start gap-2.5 px-3.5 py-3 text-left transition-colors hover:bg-raised/50 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring"
          @click="toggleMilestone(m.id)"
        >
          <!-- Status dot -->
          <span class="mt-0.5 flex size-4 shrink-0 items-center justify-center" aria-hidden="true">
            <span v-if="m.status === 'done'" class="flex size-4 items-center justify-center rounded-full bg-[#2E7D4F] text-white">
              <Check class="size-2.5" :stroke-width="3.2" />
            </span>
            <span v-else-if="m.status === 'active'" class="flex size-4 items-center justify-center rounded-full bg-[#2F6FDB]/15 ring-1 ring-inset ring-[#2F6FDB]">
              <span class="size-2 rounded-full bg-[#2F6FDB]" />
            </span>
            <span v-else-if="m.status === 'uncategorized'" class="size-3.5 rounded-full border-[1.5px] border-dashed border-muted-foreground/60" />
            <span v-else class="size-3.5 rounded-full border-[1.5px] border-input" />
          </span>

          <!-- Title, status pill, done_when, segmented task strip -->
          <span class="flex min-w-0 flex-1 flex-col gap-1">
            <span class="flex flex-wrap items-center gap-1.5">
              <span class="text-[14px] font-semibold leading-5 text-foreground">{{ m.title }}</span>
              <span v-if="m.status !== 'uncategorized'" :class="cn('inline-flex items-center rounded-full px-2 py-px text-[11px] font-medium', STATUS_BADGE[m.status].cls)">
                {{ STATUS_BADGE[m.status].label }}
              </span>
            </span>
            <span v-if="m.done_when" class="at-wrap text-xs leading-[18px] text-muted-foreground">{{ m.done_when }}</span>
            <span v-if="m.allThreads.length > 0 && m.status === 'active'" class="mt-0.5 flex max-w-[180px] items-center gap-1" aria-hidden="true">
              <span
                v-for="t in m.allThreads"
                :key="t.id"
                class="h-[3.5px] flex-1 rounded-full bg-border"
                :style="segmentColor(t) ? { backgroundColor: segmentColor(t) } : undefined"
              />
            </span>
          </span>

          <!-- Task count + expand chevron -->
          <span class="mt-0.5 flex shrink-0 items-center gap-1.5 text-xs text-muted-foreground">
            <span class="whitespace-nowrap">
              <span v-if="m.status === 'done' && m.done_at && !compact" class="hidden sm:inline">{{ m.done_at }} · </span>
              <template v-if="m.allThreads.length > 0">{{ m.doneCount }}/{{ m.allThreads.length }} 个任务</template>
              <template v-else>还没拆任务</template>
            </span>
            <ChevronDown :class="cn('size-4 shrink-0 transition-transform duration-150', !isRowOpen(m) && '-rotate-90')" :stroke-width="1.8" />
          </span>
        </button>

        <!-- Expanded structured task rows -->
        <div v-if="isRowOpen(m)" class="divide-y divide-border/50 border-t border-border/70 bg-background/45">
          <p v-if="m.shownThreads.length === 0" class="px-4 py-3 text-xs text-muted-foreground">
            {{ filter === "all" ? "这个里程碑还没有拆出任务。" : "这个里程碑下没有符合当前筛选的任务。" }}
          </p>
          <TaskProgressRow
            v-for="t in m.shownThreads"
            :key="t.id"
            :pid="pid"
            :thread="t"
            :waiting-map="waitingMap"
            :extra-deliverables="deliverableCounts.get(t.no) ?? 0"
            :compact="compact"
            @open="(no) => emit('open', no)"
          />
        </div>
      </div>
    </div>
  </section>
</template>
