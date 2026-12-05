<script setup lang="ts">
// 子代理 (#119): the thread's sub-agent runs with their counts; a card's 查看输出 / 发消息 open
// the run's output panel, 取消 asks first. Phones get compact cards with a long-press menu. A
// thread from before sub-agents (tasks, no runs) shows its old task list, read only.
import { $t } from "@/i18n";
import { computed, ref, watch } from "vue";
import { threads as threadActions } from "@/api/actions";
import { useAction } from "@/api/mutations";
import { keys, useAgents, useTasks } from "@/api/queries";
import type { ThreadView } from "@/api/views";
import ActionSheet, { type SheetAction } from "@/components/common/ActionSheet.vue";
import ConfirmAction from "@/components/common/ConfirmAction.vue";
import Loading from "@/components/common/Loading.vue";
import { useSheetForm } from "@/lib/sheet";
import { useNow } from "@/lib/useNow";
import TasksView from "../threadviews/TasksView.vue";
import AgentCard from "./AgentCard.vue";
import AgentOutput from "./AgentOutput.vue";
import { countsLine, runActive, runBusy, runCounts, runMessageable, sortRuns, type AgentRun } from "./agents";

/** focus: a handle to open once the runs are loaded (an agent event's link). */
const props = defineProps<{ thread: ThreadView; focus?: string | null }>();
const emit = defineEmits<{ focused: [] }>();
const agents = useAgents(() => props.thread.id);
const runs = computed(() => sortRuns(agents.data.value?.items ?? []));
const counts = computed(() => runCounts(runs.value));
const legacy = useTasks(() => (agents.data.value && runs.value.length === 0 ? props.thread.id : undefined));
const showLegacy = computed(() => runs.value.length === 0 && (legacy.data.value?.length ?? 0) > 0);
const now = useNow(() => runs.value.some(runBusy));
const form = useSheetForm();
const compact = computed(() => form.value !== "dialog");

const shown = ref<{ handle: string; title: string; message: boolean } | null>(null);
const show = (r: AgentRun, message = false) => (shown.value = { handle: r.handle, title: r.title, message });
watch(
  [() => props.focus, runs] as const,
  ([h, list]) => {
    const r = h ? list.find((x) => x.handle === h) : undefined;
    if (!r) return;
    show(r);
    emit("focused");
  },
  { immediate: true },
);

const cancelling = ref<AgentRun | null>(null);
const cancelOpen = computed({ get: () => cancelling.value !== null, set: (v: boolean) => v || (cancelling.value = null) });
const cancel = useAction((handle: string) => threadActions.cancelAgent(props.thread.id, handle), {
  invalidate: () => [keys.agents(props.thread.id)],
  success: $t("已取消"),
});

const menuFor = ref<AgentRun | null>(null);
const menuOpen = computed({ get: () => menuFor.value !== null, set: (v: boolean) => v || (menuFor.value = null) });
const menuActions = computed<SheetAction[]>(() => {
  const r = menuFor.value;
  if (!r) return [];
  const out: SheetAction[] = [{ key: "output", label: $t("查看输出") }];
  if (runMessageable(r)) out.push({ key: "message", label: $t("发消息") });
  if (runActive(r)) out.push({ key: "cancel", label: $t("取消子代理"), danger: true });
  return out;
});
const MENU: Record<string, (r: AgentRun) => void> = {
  output: (r) => show(r),
  message: (r) => show(r, true),
  cancel: (r) => (cancelling.value = r),
};
const onMenu = (key: string) => menuFor.value && MENU[key]?.(menuFor.value);
</script>

<template>
  <Loading v-if="agents.isLoading.value" class="py-6" />
  <TasksView v-else-if="showLegacy" :thread="thread" />
  <template v-else>
    <span v-if="runs.length" class="text-xs text-muted-foreground" data-agent-counts>{{ countsLine(counts) }}</span>
    <p v-else class="text-[13px] text-muted-foreground">{{ $t("组长还没有派出子代理") }}</p>
    <div class="flex flex-col gap-2">
      <AgentCard
        v-for="r in runs"
        :key="r.id"
        :run="r"
        :now="now"
        :compact="compact"
        @output="show(r)"
        @message="show(r, true)"
        @cancel="cancelling = r"
        @menu="menuFor = r"
      />
    </div>
  </template>
  <AgentOutput :tid="thread.id" :handle="shown?.handle ?? null" :title="shown?.title" :focus-message="shown?.message" @close="shown = null" />
  <ActionSheet v-model:open="menuOpen" :title="menuFor ? `${menuFor.handle} · ${menuFor.title}` : undefined" :actions="menuActions" @select="onMenu" />
  <ConfirmAction
    v-model:open="cancelOpen"
    :title="$t('取消 {name}？', { name: cancelling?.handle ?? '' })"
    :description="$t('子代理会停下，组长会收到取消结果。')"
    :confirm-label="$t('取消子代理')"
    @confirm="cancelling && cancel.mutate(cancelling.handle)"
  />
</template>
