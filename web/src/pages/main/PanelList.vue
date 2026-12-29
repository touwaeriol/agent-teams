<script setup lang="ts">
// The right panel before a thread is opened: "任务" with search, filter, expand and close;
// the project's newest deliverables; then the thread list in status groups (folds per user):
// 交付物 → 等你处理 → 进行中 → 已暂停 → 已完成 → 已归档. With `sheet` (the phone overview) the
// header is the caller's: only the search box (opened from there) and the list show.
import { $t } from "@/i18n";
import { Filter, Maximize2, Minimize2, Search, X } from "lucide-vue-next";
import { computed, ref, watch } from "vue";
import { useRouter } from "vue-router";
import { useMilestones, useProject, useWaiting } from "@/api/queries";
import type { ThreadView } from "@/api/views";
import DeliverableStrip from "@/components/app/DeliverableStrip.vue";
import MilestoneList from "@/components/app/milestones/MilestoneList.vue";
import ThreadList from "@/components/app/ThreadList.vue";
import IconButton from "@/components/common/IconButton.vue";
import Loading from "@/components/common/Loading.vue";
import SegmentedTabs from "@/components/common/SegmentedTabs.vue";
import { useScrollMemory } from "@/lib/scrollMemory";
import { filterActive, LIST_GROUPS, loadFolded, saveFolded, visibleOrder, type Folded } from "@/lib/threadList";
import { threadShortcut } from "@/lib/shortcuts";
import { listFilterOf, listView } from "@/lib/threadListView";
import { waitingItemsOf } from "@/lib/inbox";
import { cardsByThread } from "@/lib/pending";
import { useProjectUi } from "@/stores/projectUi";
import { waitingIndex } from "./logic";
import { defaultView, milestoneSummary, PANEL_VIEWS, type PanelView } from "./panelView";

const props = withDefaults(
  defineProps<{ pid: string; threads: ThreadView[]; loading: boolean; userId: string; expanded?: boolean; sheet?: boolean; active?: boolean; selected?: number | null }>(),
  { expanded: false, sheet: false, active: true, selected: null },
);
const emit = defineEmits<{ open: [no: number]; close: []; expand: []; library: [] }>();
const router = useRouter();
const project = useProject(() => props.pid);
const milestones = useMilestones(() => props.pid);
const summary = computed(() => milestoneSummary(project.data.value, milestones.data.value));
const { ui, update } = useProjectUi(() => props.pid);
const waiting = useWaiting(() => props.pid);
const index = computed(() => waitingIndex(waiting.data.value?.questions));
const cards = computed(() => cardsByThread(waiting.data.value?.questions));
const waitingItems = computed(() => waitingItemsOf(waiting.data.value, project.data.value, props.threads));

// Search and filters live per project outside the panel, so the open thread's 上一个 / 下一个 follow them.
const view = computed(() => listView(props.pid));
const filter = computed(() => listFilterOf(view.value));
const filtering = computed(() => filterActive(filter.value));

const folded = ref<Folded>(loadFolded(props.userId));
watch(() => props.userId, (u) => (folded.value = loadFolded(u)));
/** `sheet` is OverviewPane (the phone's sheet, the left column of medium windows), which has a 资料库 tab: there the deliverables start folded, until the user has folded or opened them. */
const stripFolded = computed(() => folded.value.deliverables ?? props.sheet);
function fold(id: string, value: boolean) {
  folded.value = { ...folded.value, [id]: value };
  saveFolded(props.userId, folded.value);
}

// Searching or filtering switches to the full list, which it filters across all tasks.
const mode = computed<PanelView>({
  get: () => (view.value.searching || filtering.value ? "threads" : (ui.value.panelView ?? defaultView(props.sheet, summary.value.state))),
  set: (v) => {
    if (v === "milestones") {
      view.value.searching = false;
      view.value.q = "";
      clearFilter();
    }
    update({ panelView: v });
    if (!props.sheet) void router.replace({ query: { panel: v } });
  },
});
const editMilestones = () => void router.push(`/projects/${props.pid}/overview?edit=1`);

function toggleSearch() {
  view.value.searching = !view.value.searching;
  if (!view.value.searching) view.value.q = "";
}
function clearFilter() {
  view.value.groups = [];
  view.value.withDeliverable = false;
}
const library = () => (props.sheet ? emit("library") : void router.replace({ query: { panel: "library" } }));

const scroller = ref<HTMLElement | null>(null);
useScrollMemory(() => (props.pid ? `panel-list:${props.sheet ? "sheet" : "side"}:${props.pid}` : null), scroller, () => props.active);

// Alt+↓ opens the first thread of the list, Alt+↑ the last (inside a thread they move to its neighbours).
function onKey(e: KeyboardEvent) {
  const which = threadShortcut(e);
  if (which !== "prev" && which !== "next") return;
  const order = visibleOrder(props.threads, filter.value, index.value, folded.value);
  const no = which === "next" ? order[0] : order[order.length - 1];
  if (no === undefined) return;
  e.preventDefault();
  emit("open", no);
}
watch(
  () => props.active,
  (on, _prev, onCleanup) => {
    if (!on) return;
    window.addEventListener("keydown", onKey, true);
    onCleanup(() => window.removeEventListener("keydown", onKey, true));
  },
  { immediate: true },
);
</script>

<template>
  <header v-if="!sheet" class="flex h-14 shrink-0 items-center gap-0.5 border-b border-border pl-4 pr-2.5">
    <div class="flex min-w-0 flex-1"><SegmentedTabs v-model="mode" :items="PANEL_VIEWS" :aria-label="$t('任务视图')" /></div>
    <IconButton :label="$t('搜索任务')" :active="view.searching" @click="toggleSearch"><Search :stroke-width="1.8" /></IconButton>
    <el-popover v-if="mode === 'threads'" trigger="click" placement="bottom-end" :width="220" :show-arrow="false" popper-class="!p-3">
      <template #reference>
        <span class="relative inline-flex">
          <IconButton :label="$t('筛选')" :active="filtering"><Filter :stroke-width="1.8" /></IconButton>
          <span v-if="filtering" class="pointer-events-none absolute right-1.5 top-1.5 size-1.5 rounded-full bg-warn" aria-hidden="true" />
        </span>
      </template>
      <div class="flex flex-col gap-2 text-[13px]" :aria-label="$t('筛选任务')">
        <span class="text-xs text-muted-foreground">{{ $t("状态") }}</span>
        <el-checkbox-group v-model="view.groups" class="flex flex-col">
          <el-checkbox v-for="g in LIST_GROUPS" :key="g.id" :value="g.id" :label="g.label" class="!h-7" />
        </el-checkbox-group>
        <span class="border-t pt-2 text-xs text-muted-foreground">{{ $t("交付物") }}</span>
        <el-checkbox v-model="view.withDeliverable" :label="$t('有交付物')" class="!h-7" />
        <button v-if="filtering" type="button" class="self-start text-xs text-muted-foreground underline-offset-2 hover:underline" @click="clearFilter">{{ $t("清除筛选") }}</button>
      </div>
    </el-popover>
    <IconButton :label="expanded ? $t('收起面板') : $t('展开面板')" @click="emit('expand')">
      <Minimize2 v-if="expanded" :stroke-width="1.8" />
      <Maximize2 v-else :stroke-width="1.8" />
    </IconButton>
    <IconButton :label="$t('关闭')" @click="emit('close')"><X :stroke-width="1.8" /></IconButton>
  </header>
  <div v-if="sheet" class="flex shrink-0 gap-2 px-3.5 pt-1" role="tablist" :aria-label="$t('任务视图')">
    <button
      v-for="v in PANEL_VIEWS"
      :key="v.id"
      type="button"
      role="tab"
      :aria-selected="mode === v.id"
      :class="['h-8 rounded-full border px-3.5 text-[13px]', mode === v.id ? 'border-foreground/60 bg-raised font-medium' : 'text-muted-foreground']"
      @click="mode = v.id"
    >
      {{ v.label }}
    </button>
  </div>
  <div v-if="view.searching" class="shrink-0 border-b border-border px-4 py-2">
    <el-input v-model="view.q" size="small" :placeholder="$t('搜索标题或进展')" clearable autofocus :aria-label="$t('搜索任务')" @keydown.esc="toggleSearch">
      <template #prefix><Search class="size-3.5" /></template>
    </el-input>
  </div>
  <div ref="scroller" :class="['scroll-thin flex min-h-0 flex-1 flex-col overflow-y-auto overflow-x-hidden overscroll-y-contain', sheet ? 'gap-3.5 px-3.5 pb-5 pt-2.5' : 'gap-5 px-5 pb-6 pt-4']">
    <Loading v-if="loading" />
    <MilestoneList v-else-if="mode === 'milestones'" :pid="pid" :threads="threads" :waiting="waitingItems" compact @open="(no: number) => emit('open', no)" @edit="editMilestones" />
    <template v-else>
      <DeliverableStrip v-if="!view.q.trim() && !filtering" :pid="pid" :folded="stripFolded" @fold="(v) => fold('deliverables', v)" @all="library" />
      <ThreadList :threads="threads" :waiting-by-thread="index" :cards-by-thread="cards" :filter="filter" menus :selected="selected" :folded="folded" :folded-subs="ui.foldedSubs" @open="(no) => emit('open', no)" @fold="fold" @update:folded-subs="(foldedSubs) => update({ foldedSubs })" />
    </template>
  </div>
</template>
