<script setup lang="ts">
// Main board: chat with the project coordinator in the middle, the thread list (→ thread
// detail) in the resizable right panel. Phones get thread chips and the project overview sheet
// (?sheet=threads|library|schedules); medium windows have that overview in the list column (ProjectShell).
// /projects/:pid/settings[/:section] opens the project settings dialog over the board.
import { $t } from "@/i18n";
import { computed, nextTick, ref, watch, watchEffect } from "vue";
import { MessagesSquare } from "lucide-vue-next";
import { useRoute, useRouter } from "vue-router";
import { useIdlePrefetch } from "@/api/prefetch";
import { flattenMessages, useCoordinator, useMessages, useProject, useQuestions, useThreads } from "@/api/queries";
import type { ForwardView } from "@/api/views";
import { fabCards, provideAnswered, useProjectWaitingItems } from "@/components/app/cards/waiting";
import ForwardBar from "@/components/app/forward/ForwardBar.vue";
import ForwardDialog from "@/components/app/forward/ForwardDialog.vue";
import { isSelecting, selection, stopSelecting } from "@/lib/forward";
import SidePanel from "@/components/app/SidePanel.vue";
import EmptyState from "@/components/common/EmptyState.vue";
import SchedulesDialog from "@/components/app/schedules/SchedulesDialog.vue";
import Loading from "@/components/common/Loading.vue";
import { errorText } from "@/api/mutations";
import { sectionOf, type SettingsSection } from "@/lib/projectSettings";
import ProjectSettingsDialog from "./projectSettings/ProjectSettingsDialog.vue";
import ChatViewport from "@/components/app/outline/ChatViewport.vue";
import ComposerTop from "@/components/app/outline/ComposerTop.vue";
import CoordinatorChat from "./main/CoordinatorChat.vue";
import CoordinatorComposer from "./main/CoordinatorComposer.vue";
import MainHeader from "./main/MainHeader.vue";
import LibraryBrowser from "@/components/app/deliverables/LibraryBrowser.vue";
import type { ThreadViewId } from "@/components/app/threadMenu";
import PanelDetail from "./main/PanelDetail.vue";
import PanelList from "./main/PanelList.vue";
import MilestoneFab from "./main/MilestoneFab.vue";
import MobileOverview from "./main/MobileOverview.vue";
import ThreadChips from "./main/ThreadChips.vue";
import { COORDINATOR_COMPACT, PANEL_DEFAULT, PANEL_MIN, PANEL_WIDE, roomForChat } from "@/lib/panelWidth";
import { useElementWidth, usePanelWidth } from "@/components/app/usePanelWidth";
import { overviewPlace, overviewTabOf, useColumnTab, type OverviewTab } from "@/lib/overviewTab";
import { sidePanelOf, threadPath, type SidePanel as Panel } from "./main/logic";
import { isPanelView, type PanelView } from "./main/panelView";
import { useProjectUi, useProjectUiStore } from "@/stores/projectUi";
import { provideActive } from "@/lib/active";
import { goBackIf } from "@/lib/back";
import { useIsWide } from "@/lib/media";
import { useNavMode } from "@/components/shell/nav";
import { flushDrafts } from "@/lib/persist";
import { useReminderAlerts } from "@/lib/reminders";
import { personName } from "@/lib/people";

const props = withDefaults(defineProps<{ openNo?: number | null; view?: ThreadViewId | null; active?: boolean }>(), {
  openNo: null,
  view: null,
  active: true,
});
const route = useRoute();
const router = useRouter();
// The panel only shows from lg up (SidePanel); below that the chat has the whole width and a thread opens ThreadPage.
const panelShown = useIsWide();
const navMode = useNavMode();
/** Without the list column or the thread panel (phones, short landscape windows) the overview is a sheet. */
const place = computed(() => overviewPlace(navMode.value, panelShown.value));
const overviewSheet = computed(() => place.value === "sheet");
const isActive = provideActive(() => props.active);
watch(isActive, (on) => !on && flushDrafts());

// Freeze pid, panel and sheet while hidden under ThreadPage so leaving ?sheet=threads for a thread only hides the overview sheet.
const pid = ref(String(route.params.pid ?? ""));
const panel = ref<Panel>(sidePanelOf(route.query.panel));
const sheet = ref<OverviewTab | null>(overviewTabOf(route.query.sheet));
/** How the user left this project (panel, tab, width); for the parts that key by user alone, "anon" until they are known. */
const { ui, update, user } = useProjectUi(pid);
const userId = () => user.value ?? "anon";
watch(
  [() => String(route.params.pid ?? ""), () => route.query.panel, () => route.query.sheet, isActive, user, place] as const,
  ([nextPid, rawPanel, rawSheet, on]) => {
    const pidChanged = Boolean(nextPid) && nextPid !== pid.value;
    if (nextPid) pid.value = nextPid;
    if (on || pidChanged) {
      panel.value = sidePanelOf(rawPanel);
      sheet.value = overviewTabOf(rawSheet);
    }
    // An address naming a tab is a choice like any other; only beside the chat does it also open the panel.
    if (on && isPanelView(panel.value)) update({ panelView: panel.value, ...(place.value === "panel" && { panelOpen: true }) });
  },
  { immediate: true, flush: "post" },
);

provideAnswered();
const project = useProject(pid);
// A session has no coordinator board: its address is its own page.
watch(
  () => project.data.value?.kind,
  (kind) => kind === "session" && void router.replace(`/sessions/${pid.value}`),
  { immediate: true },
);
const coordinator = useCoordinator(pid);
const threads = useThreads(pid);
const list = computed(() => threads.data.value ?? []);
const schedules = ref(false);
const setSheet = (t: OverviewTab) => void (sheet.value ? router.replace({ query: { sheet: t } }) : router.push({ query: { sheet: t } }));
const closeSheet = () => goBackIf(router, `/projects/${pid.value}`, (back) => back.path === `/projects/${pid.value}` && !back.query.sheet);
const settings = computed(() => /^\/projects\/[^/]+\/settings(\/|$)/.test(route.path));
const section = computed(() => sectionOf(typeof route.params.section === "string" ? route.params.section : undefined));
const setSection = (s: SettingsSection) => void router.replace(`/projects/${pid.value}/settings/${s}`);
/** The list column's 资料库 tab, from the header's 资料库 button. */
const columnTab = useColumnTab();
const toggleLibraryTab = () => columnTab.set(columnTab.tab.value === "library" ? "threads" : "library", true);
/** The library panel beside the chat (desktop) or over it (phones); with the list column it is that column's tab instead. */
const libraryPanel = computed(() => panel.value === "library" && place.value !== "column");
// An old ?panel=library link in a list column layout opens the column's 资料库 tab rather than covering the page.
watch(
  () => place.value === "column" && panel.value === "library" && isActive.value,
  (legacy) => legacy && void router.replace({ query: { sheet: "library" } }),
  { immediate: true },
);
const setPanel = (p: Panel) => void router.replace({ query: p === "none" ? {} : { panel: p } });
/** The area right of the project sidebar, measured live. */
const boardEl = ref<HTMLElement | null>(null);
const board = useElementWidth(boardEl);
// The tasks panel shows when the address names a tab or a task is open; beside the chat a bare address follows what the
// user left it as, and until they choose it is open where its default width leaves the chat usable.
const leftOpen = computed(() => ui.value.panelOpen ?? board.value - PANEL_DEFAULT >= COORDINATOR_COMPACT);
const threadsPanel = computed(() => {
  if (panel.value !== "none") return isPanelView(panel.value);
  return props.openNo !== null || (place.value === "panel" && Boolean(user.value) && leftOpen.value);
});
const preferredPanel = () => ui.value.panelView ?? "threads";
const showThreads = (view: PanelView = preferredPanel()) => setPanel(view);
const closeThreads = () => {
  update({ panelOpen: false });
  if (props.openNo) void router.push(`/projects/${pid.value}`);
  else setPanel("none");
};
const toggleThreads = () => (threadsPanel.value ? closeThreads() : showThreads());
/** The open task is gone: it is not come back to, and one opened from memory (not by a link naming it) just closes. */
const projectUi = useProjectUiStore();
function threadMissing() {
  if (!props.openNo || route.params.pid !== pid.value) return;
  projectUi.forgetThread(user.value, pid.value, props.openNo);
  if (router.options.history.state.restored) void router.replace(`/projects/${pid.value}`);
}
// Panel width: one remembered width per project for the list and an open thread (opening or leaving a thread
// keeps the panel's edge where it is), clamped to the board
// less a strip of the coordinator chat.
const panelWidth = usePanelWidth(user, pid, board);
/** The coordinator chat is squeezed to a strip: clip it at its own width and make it a way back. */
const peek = computed(() => panelShown.value && threadsPanel.value && board.value - panelWidth.width.value < COORDINATOR_COMPACT);
/** The strip goes back to the coordinator chat: the thread closes and the panel narrows to give the chat room. */
const backToChat = () => {
  panelWidth.set(roomForChat(panelWidth.width.value, board.value));
  if (props.openNo) void router.push(`/projects/${pid.value}`);
};
// The strip makes the coordinator chat inert; focus inside it would be dropped, so hand it to the panel.
const mainEl = ref<HTMLElement | null>(null);
watch(peek, (on) => {
  if (!on || !mainEl.value?.contains(document.activeElement)) return;
  void nextTick(() => boardEl.value?.querySelector<HTMLElement>(`aside[aria-label="${$t("任务")}"]`)?.focus({ preventScroll: true }));
});
/** The panel is expanded (the list's expand button then shrinks it back to the default). */
const isWide = computed(() => panelWidth.width.value >= Math.min(PANEL_WIDE, panelWidth.max.value) && panelWidth.width.value > PANEL_DEFAULT);
const openThread = (no: number) => void router.push(threadPath(pid.value, no));
useReminderAlerts(() => list.value, openThread, () => isActive.value);
useIdlePrefetch(() => threads.data.value);
// Forwarding project-chat messages: the bar replaces the composer while selecting.
const cid = computed(() => coordinator.data.value?.conversation_id);
const chat = useMessages(cid);
const coordinatorQuestions = useQuestions(cid);
const selecting = computed(() => isSelecting(cid.value));
const picking = ref(false);
// Open task beside the chat on desktop: its cards are already on screen in the right panel, so CoordinatorChat skips
// repeating them while ChatFab still counts and jumps to every item in 等你处理.
const openInPanelNo = computed(() => (panelShown.value && threadsPanel.value ? props.openNo : null));
const waitingItems = useProjectWaitingItems(pid);
const taskCards = computed(() => fabCards(waitingItems.items.value, coordinatorQuestions.data.value, openInPanelNo.value));
const forwarded = (v: ForwardView) => {
  stopSelecting();
  openThread(v.thread_no);
};
const setView = (v: ThreadViewId | null) => props.openNo && void router.replace(threadPath(pid.value, props.openNo, v));

// Old links (?thread=N) open the thread route.
watchEffect(() => {
  const legacy = Number(route.query.thread);
  if (legacy) void router.replace(threadPath(pid.value, legacy));
});
</script>

<template>
  <EmptyState v-if="project.error.value" :title="$t('找不到这个项目')" :description="errorText(project.error.value)" />
  <Loading v-else-if="!project.data.value" class="h-full" />
  <div v-else ref="boardEl" class="flex h-full min-h-0 min-w-0 flex-1 overflow-hidden">
    <main ref="mainEl" :class="['relative flex min-h-0 min-w-0 flex-1', peek && 'overflow-clip']" :data-peek="peek ? '' : undefined">
      <div :class="['flex min-h-0 min-w-0 flex-1 flex-col', peek && 'min-w-[720px]']" :inert="peek || undefined">
        <MainHeader
          :project="project.data.value"
          :coordinator="coordinator.data.value"
          :threads="list"
          :panel="threadsPanel ? 'threads' : panel"
          :place="place"
          @panel="setPanel"
          @threads="toggleThreads"
          @library="toggleLibraryTab"
          @schedules="schedules = true"
          @overview="setSheet('threads')"
        />
        <ThreadChips :pid="pid" :threads="list" />
        <div class="relative flex min-h-0 flex-1 flex-col">
          <ChatViewport :cid="cid" :lead="coordinator.data.value?.employee.name" :speaker="personName(coordinator.data.value?.employee.name)" :more="taskCards">
            <div class="mx-auto flex max-w-[720px] flex-col px-4 pb-6 pt-4 page-sm:px-6 page-sm:pt-8">
              <CoordinatorChat :pid="pid" :coordinator="coordinator.data.value" :threads="list" :open-thread-no="openInPanelNo" @open-thread="openThread" />
            </div>
          </ChatViewport>
          <MilestoneFab v-if="place === 'panel' && !(panelShown && threadsPanel)" :pid="pid" :threads="list" @open="showThreads" />
        </div>
        <ForwardBar v-if="selecting" :count="selection.ids.length" @forward="picking = true" @cancel="stopSelecting" />
        <template v-else>
          <div class="shrink-0 bg-background px-3 page-sm:px-6">
            <ComposerTop :cid="cid" class="mx-auto max-w-[700px]" />
          </div>
          <CoordinatorComposer :pid="pid" :coordinator="coordinator.data.value" />
        </template>
        <ForwardDialog v-if="cid" v-model:open="picking" :cid="cid" :ids="selection.ids" :messages="flattenMessages(chat.data.value)" :threads="list" @done="forwarded" />
      </div>
      <button
        v-if="peek"
        type="button"
        :title="$t('回到项目统筹会话')"
        :aria-label="$t('回到项目统筹会话')"
        class="group absolute inset-0 z-[1] flex h-full w-full cursor-pointer flex-col items-center bg-background/70 pt-16 text-muted-foreground transition-colors hover:bg-background/45 hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-[#2F6FDB]"
        data-testid="coordinator-peek"
        @click="backToChat"
      >
        <span class="flex flex-col items-center gap-2 rounded-full border bg-panel px-1.5 py-2.5 shadow-sm transition-colors group-hover:border-[#2F6FDB]/50 group-hover:text-[#2F6FDB]">
          <MessagesSquare :size="16" :stroke-width="1.8" />
          <span class="text-[12px] leading-4 tracking-[2px] [writing-mode:vertical-rl]">{{ $t("项目统筹") }}</span>
        </span>
      </button>
    </main>
    <SidePanel
      v-if="panelShown && threadsPanel"
      :width="panelWidth.width.value"
      :min="PANEL_MIN"
      :max="panelWidth.max.value"
      :label="$t('任务')"
      :handle-label="$t('调整任务宽度')"
      @change="panelWidth.set"
      @reset="panelWidth.reset"
    >
      <PanelDetail
        v-if="props.openNo"
        :pid="pid"
        :no="props.openNo"
        :view="props.view"
        :threads="list"
        :user-id="userId()"
        @view="setView"
        @missing="threadMissing"
        @back="router.push(`/projects/${pid}?panel=${preferredPanel()}`)"
        @close="closeThreads"
      />
      <PanelList
        v-else
        :pid="pid"
        :threads="list"
        :loading="threads.isLoading.value"
        :user-id="userId()"
        :expanded="isWide"
        :active="isActive"
        @open="openThread"
        @close="closeThreads"
        @expand="panelWidth.set(isWide ? PANEL_DEFAULT : PANEL_WIDE)"
      />
    </SidePanel>
    <!-- Over the page (phones) it goes to body like BottomSheet: an ancestor with transform / filter / contain (older
         engines: [data-main]) would otherwise be its fixed box. Folds never get here: they have the list column. -->
    <Teleport to="body" :disabled="panelShown">
      <aside
        v-if="libraryPanel"
        v-show="panelShown || isActive"
        :aria-label="$t('资料库')"
        :class="['flex flex-col bg-panel', panelShown ? 'h-full w-[min(820px,56vw)] min-w-[420px] shrink-0 border-l' : 'fixed inset-0 z-30 p-safe']"
        data-library-panel
      >
        <LibraryBrowser :pid="pid" variant="panel" :active="isActive" @close="setPanel('none')" />
      </aside>
    </Teleport>
    <MobileOverview v-if="overviewSheet" :pid="pid" :tab="sheet" :title="project.data.value.name" :active="isActive" @tab="setSheet" @close="closeSheet" />
    <SchedulesDialog v-model:open="schedules" :pid="pid" />
    <ProjectSettingsDialog v-if="settings" :project="project.data.value" :section="section" @section="setSection" @close="router.push(`/projects/${pid}`)" />
  </div>
</template>
