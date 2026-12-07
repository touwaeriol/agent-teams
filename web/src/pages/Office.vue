<script setup lang="ts">
// Office page (/projects/:pid/office) inside the standard ProjectShell: a header with live counts
// and three views (办公室 / 岗位与历史 / 项目汇总). On wide screens the page splits: the views
// on the left, the session pane of whoever was clicked on the right (collapsible); narrower
// screens open the same pane full screen (a run through AgentOutput, a lead or the coordinator
// through a drawer holding their chat).
import { $t } from "@/i18n";
import { PanelRightClose, PanelRightOpen } from "lucide-vue-next";
import { computed, onBeforeUnmount, onMounted, ref, watch } from "vue";
import { RouterLink, useRoute } from "vue-router";
import { threads as threadActions } from "@/api/actions";
import { errorText, useAction } from "@/api/mutations";
import { keys, useOfficeSnapshot, useProject, useRoles, useWaiting } from "@/api/queries";
import type { AgentRunView } from "@/api/views";
import AgentOutput from "@/components/app/agents/AgentOutput.vue";
import { runActive } from "@/components/app/agents/agents";
import LiveDot from "@/components/app/LiveDot.vue";
import ConfirmAction from "@/components/common/ConfirmAction.vue";
import EmptyState from "@/components/common/EmptyState.vue";
import Loading from "@/components/common/Loading.vue";
import SegmentedTabs from "@/components/common/SegmentedTabs.vue";
import ScrollPage from "@/components/shell/ScrollPage.vue";
import { useNow } from "@/lib/useNow";
import OfficeDetailPane from "./office/OfficeDetailPane.vue";
import OfficeLiveTab from "./office/OfficeLiveTab.vue";
import OfficeRolesTab from "./office/OfficeRolesTab.vue";
import OfficeSummaryTab from "./office/OfficeSummaryTab.vue";
import { defaultSelection, runSelection, stepSelection, type OfficeSelection } from "./office/floor";
import { computeOfficeHeadline, filterRecentDoneRuns, listActiveOfficeRuns, questionForRun, type OfficeMainTab } from "./office/logic";

/** From this width the session pane sits beside the office; below it, full screen. */
const SPLIT_WIDTH = 1024;
/** Below this width the office adds the quick-pick chips. */
const PHONE_WIDTH = 768;

const route = useRoute();
const pid = computed(() => String(route.params.pid ?? ""));
const project = useProject(pid);
const snapshot = useOfficeSnapshot(pid);
const waiting = useWaiting(pid);
const rolesQuery = useRoles();

const mainTab = ref<OfficeMainTab>("live");
const selectedRoleFromSummary = ref<string | undefined>(undefined);

const runs = computed(() => snapshot.data.value?.runs ?? []);
const threads = computed(() => snapshot.data.value?.threads ?? []);
const employees = computed(() => snapshot.data.value?.employees ?? []);
const nodes = computed(() => snapshot.data.value?.nodes ?? []);
const questions = computed(() => waiting.data.value?.questions ?? []);
const roles = computed(() => rolesQuery.data.value?.roles ?? []);

const now = useNow(() => runs.value.some(runActive));

const headline = computed(() =>
  computeOfficeHeadline({ threads: threads.value, runs: runs.value, employees: employees.value, questions: questions.value, now: now.value }),
);

const tabItems = computed(() => [
  { id: "live" as const, label: $t("办公室") },
  { id: "roles" as const, label: $t("岗位与历史") },
  { id: "summary" as const, label: $t("项目汇总") },
]);

// ---- viewport ----
const width = ref(typeof window === "undefined" ? SPLIT_WIDTH : window.innerWidth);
const onResize = () => (width.value = window.innerWidth);
onMounted(() => window.addEventListener("resize", onResize, { passive: true }));
onBeforeUnmount(() => window.removeEventListener("resize", onResize));
const split = computed(() => width.value >= SPLIT_WIDTH);
const phone = computed(() => width.value < PHONE_WIDTH);

// ---- selection and session pane ----
const selection = ref<OfficeSelection | null>(null);
const paneOpen = ref(true);
const nodeFilter = ref<string | null>(null);

function select(sel: OfficeSelection) {
  selection.value = sel;
  paneOpen.value = true;
}
function closePane() {
  selection.value = null;
}
function toggleNode(id: string) {
  nodeFilter.value = nodeFilter.value === id ? null : id;
}

// Arriving on a wide screen: show whoever waits on the user, else the first running sub-agent.
let autoPicked = false;
watch(
  () => [snapshot.data.value, waiting.data.value, split.value] as const,
  ([snap, wait, wide]) => {
    if (autoPicked || !snap || !wait || !wide) return;
    autoPicked = true;
    selection.value ??= defaultSelection({ runs: runs.value, questions: questions.value, threads: threads.value });
  },
  { immediate: true },
);

/** ↑ ↓ walk the running ones first, then the finished ones. */
const stepList = computed(() => [
  ...listActiveOfficeRuns({ runs: runs.value, questions: questions.value, now: now.value }),
  ...filterRecentDoneRuns(runs.value, "all"),
]);
const prevSel = computed(() => stepSelection(stepList.value, selection.value, -1, threads.value));
const nextSel = computed(() => stepSelection(stepList.value, selection.value, 1, threads.value));
function step(dir: -1 | 1) {
  const s = dir < 0 ? prevSel.value : nextSel.value;
  if (s) selection.value = s;
}

const paneVisible = computed(() => split.value && paneOpen.value && selection.value !== null);
const runSel = computed(() => (selection.value?.kind === "run" ? selection.value : null));
/** Narrow screens: a lead or the coordinator opens in a full-screen drawer (runs use AgentOutput). */
const chatDrawerOpen = computed({
  get: () => !split.value && selection.value !== null && selection.value.kind !== "run",
  set: (v: boolean) => v || closePane(),
});

function openRun(r: AgentRunView) {
  select(runSelection(r, threads.value));
}

// ---- cancel a run (pane or roles tab) ----
type Cancelling = { handle: string; thread_id?: string | null; thread_no?: number | null };
const cancelling = ref<Cancelling | null>(null);
const cancelOpen = computed({ get: () => cancelling.value !== null, set: (v: boolean) => v || (cancelling.value = null) });
const cancelTid = (r: Cancelling) => r.thread_id || threads.value.find((t) => t.no === r.thread_no)?.id || "";
const cancelAction = useAction((r: { tid: string; handle: string }) => threadActions.cancelAgent(r.tid, r.handle), {
  invalidate: () => [keys.office(pid.value), keys.projectAllAgents(pid.value), ...(cancelling.value ? [keys.agents(cancelTid(cancelling.value))] : [])],
  success: $t("已取消"),
});
function confirmCancel() {
  const r = cancelling.value;
  const tid = r ? cancelTid(r) : "";
  if (r && tid) cancelAction.mutate({ tid, handle: r.handle });
}

function jumpToRole(defName: string) {
  selectedRoleFromSummary.value = defName;
  mainTab.value = "roles";
}
</script>

<template>
  <ScrollPage :title="$t('办公室')" class="bg-background text-foreground">
    <EmptyState v-if="snapshot.error.value" class="flex-1" :title="$t('办公室打不开')" :description="errorText(snapshot.error.value)" />
    <Loading v-else-if="!snapshot.data.value || !project.data.value" class="flex-1" />

    <template v-else>
      <header class="shrink-0 border-b bg-panel px-4 py-2.5 sm:px-5">
        <div class="flex flex-wrap items-center justify-between gap-3">
          <div class="flex min-w-0 flex-wrap items-center gap-2">
            <RouterLink :to="`/projects/${pid}/overview`" class="max-w-full truncate text-[13px] text-muted-foreground hover:text-foreground">
              {{ project.data.value.name }}
            </RouterLink>
            <span class="text-muted-foreground/60">/</span>
            <h1 class="m-0 text-base font-semibold single:hidden">{{ $t("办公室") }}</h1>
            <span class="inline-flex items-center gap-1.5 rounded-full bg-[#2E7D4F]/12 px-2.5 py-0.5 text-xs font-medium text-[#2E7D4F] dark:text-[#5FD08A]">
              <LiveDot color="currentColor" :on="headline.running > 0" :size="6" />{{ $t("实时") }}
            </span>
            <span class="text-xs text-muted-foreground" data-testid="office-summary">
              <strong class="text-foreground">{{ headline.running }}</strong> {{ $t("运行中") }}
              · <strong class="text-foreground">{{ headline.queued }}</strong> {{ $t("排队") }}
              · <strong :class="headline.attention ? 'text-[hsl(var(--warn))]' : 'text-foreground'">{{ headline.attention }}</strong> {{ $t("需关注") }}
              · <strong class="text-foreground">{{ headline.activeThreads }}</strong> {{ $t("活跃讨论串") }}
            </span>
          </div>

          <div class="flex min-w-0 max-w-full items-center gap-2">
            <SegmentedTabs v-model="mainTab" :items="tabItems" :aria-label="$t('办公室主视图')" class="min-w-0 max-w-full" />
            <button
              v-if="split && selection"
              type="button"
              class="inline-flex h-8 shrink-0 items-center gap-1 rounded-lg border bg-panel px-2.5 text-xs hover:bg-raised"
              data-pane-toggle
              @click="paneOpen = !paneOpen"
            >
              <component :is="paneOpen ? PanelRightClose : PanelRightOpen" class="size-3.5" />
              {{ paneOpen ? $t("收起详情栏") : $t("展开详情栏") }}
            </button>
          </div>
        </div>
      </header>

      <div class="flex min-h-0 min-w-0 flex-1">
        <main :class="mainTab === 'live' ? 'flex h-full min-h-0 w-full min-w-0 flex-1 flex-col p-2' : 'flex min-h-0 min-w-0 flex-1 flex-col overflow-y-auto px-3 pb-10 pt-3 sm:px-5'">
          <OfficeLiveTab
            v-if="mainTab === 'live'"
            :threads="threads"
            :runs="runs"
            :employees="employees"
            :nodes="nodes"
            :roles="roles"
            :questions="questions"
            :now="now"
            :selected="selection"
            :node-filter="nodeFilter"
            :phone="phone"
            @select="select"
            @toggle-node="toggleNode"
          />

          <OfficeRolesTab
            v-else-if="mainTab === 'roles'"
            :pid="pid"
            :threads="threads"
            :live-runs="runs"
            :roles="roles"
            :questions="questions"
            :selected-run-id="runSel ? (runs.find((r) => r.handle === runSel!.handle && r.thread_no === runSel!.threadNo)?.id ?? null) : null"
            :initial-role="selectedRoleFromSummary"
            :now="now"
            @open-run="openRun"
            @cancel-run="(r) => (cancelling = r)"
          />

          <OfficeSummaryTab v-else :pid="pid" :nodes="nodes" :roles="roles" @pick-role="jumpToRole" />
        </main>

        <aside v-if="paneVisible && selection" class="flex min-h-0 w-[440px] shrink-0 flex-col border-l bg-panel xl:w-[480px]" data-office-pane>
          <OfficeDetailPane
            :pid="pid"
            :selection="selection"
            :threads="threads"
            :employees="employees"
            :questions="questions"
            :has-prev="prevSel !== null"
            :has-next="nextSel !== null"
            @close="closePane"
            @step="step"
            @select="select"
            @cancel="(r) => (cancelling = r)"
          />
        </aside>
      </div>

      <!-- Narrow screens: a run full screen (AgentOutput), a lead or the coordinator in a drawer -->
      <AgentOutput
        v-if="!split"
        :tid="runSel?.tid ?? ''"
        :handle="runSel?.handle ?? null"
        :title="runSel?.title"
        :pid="pid"
        :thread-no="runSel?.threadNo"
        :waiting-question="runSel ? questionForRun(questions, runSel.threadNo, runSel.handle) : null"
        :runs="stepList"
        show-thread-link
        @close="closePane"
        @select="(t) => select({ kind: 'run', tid: t.tid, handle: t.handle, title: t.title, threadNo: t.threadNo ?? null })"
      />
      <el-drawer v-if="!split" v-model="chatDrawerOpen" direction="rtl" size="100%" :with-header="false" append-to-body class="at-agent-drawer">
        <OfficeDetailPane
          v-if="selection && selection.kind !== 'run'"
          :pid="pid"
          :selection="selection"
          :threads="threads"
          :employees="employees"
          :questions="questions"
          back
          class="h-full"
          @close="closePane"
          @select="select"
        />
      </el-drawer>

      <ConfirmAction
        v-model:open="cancelOpen"
        :title="$t('取消 {name}？', { name: cancelling?.handle ?? '' })"
        :description="$t('子代理会停下，组长会收到取消结果。')"
        :confirm-label="$t('取消子代理')"
        @confirm="confirmCancel"
      />
    </template>
  </ScrollPage>
</template>
