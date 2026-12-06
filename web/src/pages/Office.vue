<script setup lang="ts">
// Redesigned Office page (/projects/:pid/office):
// Cross-thread real-time "who is doing what" console inside the standard ProjectShell
// with full light/dark theme support, 3 tabs (总览 / 岗位与历史 / 项目汇总),
// lightweight pixel workspaces, and the shared Run Detail Drawer.
import { $t } from "@/i18n";
import { ArrowUpRight } from "lucide-vue-next";
import { computed, ref } from "vue";
import { RouterLink, useRoute } from "vue-router";
import { threads as threadActions } from "@/api/actions";
import { errorText, useAction } from "@/api/mutations";
import { keys, useOfficeSnapshot, useProject, useRoles, useWaiting } from "@/api/queries";
import type { AgentRunView } from "@/api/views";
import AgentCard from "@/components/app/agents/AgentCard.vue";
import AgentOutput from "@/components/app/agents/AgentOutput.vue";
import { runActive, sortRuns } from "@/components/app/agents/agents";
import LiveDot from "@/components/app/LiveDot.vue";
import AdaptiveSheet from "@/components/common/AdaptiveSheet.vue";
import ConfirmAction from "@/components/common/ConfirmAction.vue";
import EmptyState from "@/components/common/EmptyState.vue";
import Loading from "@/components/common/Loading.vue";
import SegmentedTabs from "@/components/common/SegmentedTabs.vue";
import NavBar from "@/components/shell/NavBar.vue";
import { useNow } from "@/lib/useNow";
import OfficeLiveTab from "./office/OfficeLiveTab.vue";
import OfficeRolesTab from "./office/OfficeRolesTab.vue";
import OfficeSummaryTab from "./office/OfficeSummaryTab.vue";
import {
  computeOfficeHeadline,
  questionForRun,
  resolveThreadLead,
  type OfficeMainTab,
} from "./office/logic";

const route = useRoute();
const pid = computed(() => String(route.params.pid ?? ""));
const project = useProject(pid);
const snapshot = useOfficeSnapshot(pid);
const waiting = useWaiting(pid);
const rolesQuery = useRoles();

const mainTab = ref<OfficeMainTab>("live");
const focusThread = ref<number | null>(null);
const selectedRoleFromSummary = ref<string | undefined>(undefined);

const runs = computed(() => snapshot.data.value?.runs ?? []);
const threads = computed(() => snapshot.data.value?.threads ?? []);
const employees = computed(() => snapshot.data.value?.employees ?? []);
const nodes = computed(() => snapshot.data.value?.nodes ?? []);
const ci = computed(() => snapshot.data.value?.ci ?? {});
const questions = computed(() => waiting.data.value?.questions ?? []);
const roles = computed(() => rolesQuery.data.value?.roles ?? []);

const now = useNow(() => runs.value.some(runActive));

const headline = computed(() =>
  computeOfficeHeadline({
    threads: threads.value,
    runs: runs.value,
    questions: questions.value,
    now: now.value,
  }),
);

const tabItems = computed(() => [
  { id: "live" as const, label: $t("总览") },
  { id: "roles" as const, label: $t("岗位与历史") },
  { id: "summary" as const, label: $t("项目汇总") },
]);

// Shared Run Detail Drawer state
const drawerTarget = ref<{ tid: string; handle: string; title?: string; threadNo?: number | null; message: boolean } | null>(null);
const selectedRunId = computed(() => {
  if (!drawerTarget.value) return null;
  return runs.value.find((r) => r.handle === drawerTarget.value?.handle && r.thread_no === drawerTarget.value?.threadNo)?.id ?? null;
});

function openRun(r: AgentRunView, message = false) {
  const tid = r.thread_id || threads.value.find((t) => t.no === r.thread_no)?.id || "";
  if (!tid) return;
  drawerTarget.value = { tid, handle: r.handle, title: r.title, threadNo: r.thread_no ?? null, message };
}

// Cancel run confirmation from list cards
const cancelling = ref<AgentRunView | null>(null);
const cancelOpen = computed({ get: () => cancelling.value !== null, set: (v: boolean) => v || (cancelling.value = null) });
const cancelAction = useAction(
  (r: { tid: string; handle: string }) => threadActions.cancelAgent(r.tid, r.handle),
  {
    invalidate: () => [
      keys.office(pid.value),
      keys.projectAllAgents(pid.value),
      ...(cancelling.value?.thread_id ? [keys.agents(cancelling.value.thread_id)] : []),
    ],
    success: $t("已取消"),
  },
);
function confirmCancel() {
  const r = cancelling.value;
  if (!r) return;
  const tid = r.thread_id || threads.value.find((t) => t.no === r.thread_no)?.id || "";
  if (tid) cancelAction.mutate({ tid, handle: r.handle });
}

// Lead quick status sheet when clicking a lead in the pixel workspace or group header
const leadSheetNo = ref<number | null>(null);
const leadSheetOpen = computed({ get: () => leadSheetNo.value !== null, set: (v: boolean) => v || (leadSheetNo.value = null) });
const leadThread = computed(() => (leadSheetNo.value !== null ? threads.value.find((t) => t.no === leadSheetNo.value) ?? null : null));
const leadInfo = computed(() => (leadThread.value ? resolveThreadLead(leadThread.value, employees.value) : null));
const leadThreadRuns = computed(() =>
  leadSheetNo.value !== null ? sortRuns(runs.value.filter((r) => r.thread_no === leadSheetNo.value)) : [],
);

function jumpToRole(defName: string) {
  selectedRoleFromSummary.value = defName;
  mainTab.value = "roles";
}
</script>

<template>
  <div class="flex min-h-full flex-col bg-background text-foreground">
    <NavBar :title="$t('办公室')" />

    <EmptyState v-if="snapshot.error.value" class="flex-1" :title="$t('办公室打不开')" :description="errorText(snapshot.error.value)" />
    <Loading v-else-if="!snapshot.data.value || !project.data.value" class="flex-1" />

    <template v-else>
      <!-- Top page bar -->
      <header class="border-b bg-panel px-4 py-3 sm:px-6">
        <div class="mx-auto flex max-w-[1240px] flex-wrap items-center justify-between gap-3">
          <div class="flex flex-wrap items-center gap-2">
            <RouterLink :to="`/projects/${pid}/overview`" class="text-[13px] text-muted-foreground hover:text-foreground">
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

          <SegmentedTabs v-model="mainTab" :items="tabItems" :aria-label="$t('办公室主视图')" />
        </div>
      </header>

      <!-- Main content container -->
      <main class="mx-auto flex w-full max-w-[1240px] flex-1 flex-col px-4 pb-12 pt-4 sm:px-6">
        <OfficeLiveTab
          v-if="mainTab === 'live'"
          v-model:focus-thread="focusThread"
          :pid="pid"
          :threads="threads"
          :runs="runs"
          :employees="employees"
          :nodes="nodes"
          :ci="ci"
          :roles="roles"
          :questions="questions"
          :selected-run-id="selectedRunId"
          :now="now"
          @open-run="openRun"
          @cancel-run="(r) => (cancelling = r)"
          @open-lead="(no) => (leadSheetNo = no)"
        />

        <OfficeRolesTab
          v-else-if="mainTab === 'roles'"
          :pid="pid"
          :threads="threads"
          :live-runs="runs"
          :roles="roles"
          :questions="questions"
          :selected-run-id="selectedRunId"
          :initial-role="selectedRoleFromSummary"
          :now="now"
          @open-run="openRun"
          @cancel-run="(r) => (cancelling = r)"
        />

        <OfficeSummaryTab
          v-else
          :pid="pid"
          :nodes="nodes"
          :roles="roles"
          @pick-role="jumpToRole"
        />
      </main>

      <!-- Shared Run Detail Drawer (Desktop right el-drawer / Mobile full-screen) -->
      <AgentOutput
        :tid="drawerTarget?.tid ?? ''"
        :handle="drawerTarget?.handle ?? null"
        :title="drawerTarget?.title"
        :pid="pid"
        :thread-no="drawerTarget?.threadNo"
        :focus-message="drawerTarget?.message"
        :waiting-question="drawerTarget ? questionForRun(questions, drawerTarget.threadNo, drawerTarget.handle) : null"
        :runs="runs"
        show-thread-link
        @close="drawerTarget = null"
        @select="(t) => (drawerTarget = { ...t, message: false })"
      />

      <!-- Lead quick summary sheet -->
      <AdaptiveSheet
        v-model:open="leadSheetOpen"
        :title="leadThread ? `#${leadThread.no} ${leadThread.title}` : $t('讨论串组长')"
        :description="leadInfo ? (leadInfo.nodeName ? `${leadInfo.name} · ${leadInfo.nodeName}` : leadInfo.name) : undefined"
        width="min(560px, calc(100vw - 32px))"
        detent="large"
      >
        <div v-if="leadThread && leadInfo" class="flex flex-col gap-3 py-1">
          <div class="rounded-lg bg-raised px-3 py-2 text-xs">
            <span class="text-muted-foreground">{{ $t("组长状态") }}：</span>
            <strong class="text-foreground">{{ leadInfo.doing }}</strong>
          </div>
          <div v-if="leadThreadRuns.length" class="flex flex-col gap-2">
            <span class="text-xs font-medium text-muted-foreground">{{ $t("本讨论串子代理 ({n})", { n: leadThreadRuns.length }) }}</span>
            <AgentCard
              v-for="r in leadThreadRuns"
              :key="r.id"
              :run="r"
              :now="now"
              @output="(leadSheetNo = null), openRun(r)"
              @message="(leadSheetNo = null), openRun(r, true)"
              @cancel="(leadSheetNo = null), (cancelling = r)"
            />
          </div>
          <RouterLink
            :to="`/projects/${pid}/threads/${leadThread.no}`"
            class="inline-flex h-9 items-center justify-center gap-1 rounded-lg bg-primary px-4 text-[13px] font-medium text-primary-foreground hover:opacity-90"
            @click="leadSheetNo = null"
          >
            {{ $t("进入讨论串与组长对话") }} <ArrowUpRight class="size-4" />
          </RouterLink>
        </div>
      </AdaptiveSheet>

      <ConfirmAction
        v-model:open="cancelOpen"
        :title="$t('取消 {name}？', { name: cancelling?.handle ?? '' })"
        :description="$t('子代理会停下，组长会收到取消结果。')"
        :confirm-label="$t('取消子代理')"
        @confirm="confirmCancel"
      />
    </template>
  </div>
</template>
