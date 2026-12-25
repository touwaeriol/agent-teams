<script setup lang="ts">
// The right panel before a thread is opened, two views of the same threads (design/work/panelView.ts): 里程碑 (the
// milestones with their threads) and 全部任务 (search, filter, the project's newest deliverables, then status groups with
// folds per user: 交付物 → 等你处理 → 进行中 → 已暂停 → 已完成 → 已归档). With `sheet` (the phone overview) the header is the
// caller's: the view switch, the search box (opened from there) and the list show.
import { $t } from "@/i18n";
import { Filter, Maximize2, Minimize2, Search, X } from "lucide-vue-next";
import { computed, ref, watch } from "vue";
import { useRouter } from "vue-router";
import { useWaiting } from "@/api/queries";
import type { ThreadView } from "@/api/views";
import DeliverableStrip from "@/components/app/DeliverableStrip.vue";
import ThreadList from "@/components/app/ThreadList.vue";
import IconButton from "@/components/common/IconButton.vue";
import Loading from "@/components/common/Loading.vue";
import { useScrollMemory } from "@/lib/scrollMemory";
import { filterActive, LIST_GROUPS, loadFolded, saveFolded, visibleOrder, type Folded } from "@/lib/threadList";
import { threadShortcut } from "@/lib/shortcuts";
import { listFilterOf, listView } from "@/lib/threadListView";
import { cardsByThread } from "@/lib/pending";
import SegmentedTabs from "@/components/common/SegmentedTabs.vue";
import { PANEL_VIEWS, panelView, setPanelView, type PanelView } from "@/design/work/panelView";
import { MilestoneList } from "@/design/work/slots";
import { waitingIndex } from "./logic";

const props = withDefaults(
  defineProps<{ pid: string; threads: ThreadView[]; loading: boolean; userId: string; expanded?: boolean; sheet?: boolean; active?: boolean; selected?: number | null }>(),
  { expanded: false, sheet: false, active: true, selected: null },
);
const emit = defineEmits<{ open: [no: number]; expand: []; library: [] }>();
const router = useRouter();
const waiting = useWaiting(() => props.pid);
const index = computed(() => waitingIndex(waiting.data.value?.questions));
const cards = computed(() => cardsByThread(waiting.data.value?.questions));

// Search and filters live per project outside the panel, so the open thread's 上一个 / 下一个 follow them.
const view = computed(() => listView(props.pid));
const filter = computed(() => listFilterOf(view.value));
const filtering = computed(() => filterActive(filter.value));

const folded = ref<Folded>(loadFolded(props.userId));
watch(() => props.userId, (u) => (folded.value = loadFolded(u)));
function fold(id: string, value: boolean) {
  folded.value = { ...folded.value, [id]: value };
  saveFolded(props.userId, folded.value);
}

// Searching from the milestones goes to the full list, which it searches.
const mode = computed<PanelView>({
  get: () => (view.value.searching || filtering.value ? "threads" : panelView(props.pid)),
  set: (v) => {
    if (v === "milestones") {
      view.value.searching = false;
      view.value.q = "";
      clearFilter();
    }
    setPanelView(props.pid, v);
    if (!props.sheet) void router.replace({ query: { panel: v } });
  },
});
const editMilestones = () => void router.push(`/projects/${props.pid}/overview`);

function toggleSearch() {
  view.value.searching = !view.value.searching;
  if (!view.value.searching) view.value.q = "";
}
function clearFilter() {
  view.value.groups = [];
  view.value.withDeliverable = false;
}
const library = () => (props.sheet ? emit("library") : void router.replace({ query: { panel: "library" } }));
const close = () => void router.push(`/projects/${props.pid}`);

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
    <div class="flex min-w-0 flex-1"><SegmentedTabs v-model="mode" :items="PANEL_VIEWS" aria-label="任务看法" /></div>
    <IconButton :label="$t('搜索讨论串')" :active="view.searching" @click="toggleSearch"><Search :stroke-width="1.8" /></IconButton>
    <el-popover v-if="mode === 'threads'" trigger="click" placement="bottom-end" :width="220" :show-arrow="false" popper-class="!p-3">
      <template #reference>
        <span class="relative inline-flex">
          <IconButton :label="$t('筛选')" :active="filtering"><Filter :stroke-width="1.8" /></IconButton>
          <span v-if="filtering" class="pointer-events-none absolute right-1.5 top-1.5 size-1.5 rounded-full bg-[#C2570C]" aria-hidden="true" />
        </span>
      </template>
      <div class="flex flex-col gap-2 text-[13px]" :aria-label="$t('筛选讨论串')">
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
    <IconButton :label="$t('关闭')" @click="close"><X :stroke-width="1.8" /></IconButton>
  </header>
  <div v-if="sheet" class="flex shrink-0 gap-2 px-5 pt-1" role="tablist" aria-label="任务看法">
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
    <el-input v-model="view.q" size="small" :placeholder="$t('搜索标题或进展')" clearable autofocus :aria-label="$t('搜索讨论串')" @keydown.esc="toggleSearch">
      <template #prefix><Search class="size-3.5" /></template>
    </el-input>
  </div>
  <div ref="scroller" class="scroll-thin flex min-h-0 flex-1 flex-col gap-5 overflow-y-auto overflow-x-hidden overscroll-y-contain px-5 pb-6 pt-4">
    <Loading v-if="loading" />
    <component :is="MilestoneList" v-else-if="mode === 'milestones'" :pid="pid" :threads="threads" compact @open="(no: number) => emit('open', no)" @edit="editMilestones" />
    <template v-else>
      <DeliverableStrip v-if="!view.q.trim() && !filtering" :pid="pid" :folded="Boolean(folded.deliverables)" @fold="(v) => fold('deliverables', v)" @all="library" />
      <ThreadList :threads="threads" :waiting-by-thread="index" :cards-by-thread="cards" :filter="filter" menus :selected="selected" :folded="folded" @open="(no) => emit('open', no)" @fold="fold" />
    </template>
  </div>
</template>
