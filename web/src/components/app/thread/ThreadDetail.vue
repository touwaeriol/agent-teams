<script setup lang="ts">
// One thread, chat only (like Claude Code's thread panel): the capsule header, the
// conversation between you and the lead — question cards (answered ones collapsed to your
// choice), the lead's checklist, plans, published files and the acceptance card sit where they
// happened — and the message box (the wake-ups waiting to fire are the header's timer pill). 子代理 / 交付物 / 成员 open in a dialog over the chat; the sub-agents pill (header, or above the message box on phones) counts the running runs.
import { computed, provide, ref, watch } from "vue";
import { threads as threadActions } from "@/api/actions";
import { useAction } from "@/api/mutations";
import { keys } from "@/api/queries";
import type { ThreadView } from "@/api/views";
import { useSubtreeActive } from "@/lib/active";
import { usePane } from "@/lib/layout";
import { readLocal, writeLocal } from "@/lib/persist";
import { leadOf } from "@/lib/present";
import { cn } from "@/lib/utils";
import { OPEN_AGENT } from "../agents/agents";
import ChatViewport from "../outline/ChatViewport.vue";
import ComposerTop from "../outline/ComposerTop.vue";
import { planOpenKey, planOpenOf, planOpenValue } from "../plan/fold";
import PlanChecklist from "../plan/PlanChecklist.vue";
import type { ThreadViewId } from "../threadMenu";
import ThreadViewDialog from "../threadviews/ThreadViewDialog.vue";
import DetailHeader from "./DetailHeader.vue";
import type { ExpandLink, ThreadNav } from "./detail";
import LeadComposer from "./LeadComposer.vue";
import SubthreadStrip from "./SubthreadStrip.vue";
import ThreadChat from "./ThreadChat.vue";

const props = withDefaults(
  defineProps<{
    pid: string;
    thread: ThreadView;
    /** The view open over the chat. */
    view: ThreadViewId | null;
    /** Expand (panel → full page) or collapse (full page → panel); omitted where it would do nothing. */
    expand?: ExpandLink;
    /** Where the full page is, for the ⋯ menu (panel only). */
    fullHref?: string;
    /** `page`: the full-page view, chat centered at reading width. */
    layout?: "panel" | "page";
    /** 上一个 / 下一个讨论串 in the list the user came from. */
    nav?: ThreadNav;
    /** Show ✕ (off on phones, where ‹ already goes back to the list). */
    closable?: boolean;
  }>(),
  { layout: "panel", expand: undefined, fullHref: undefined, nav: undefined, closable: true },
);
const emit = defineEmits<{ view: [view: ThreadViewId | null]; back: []; close: [] }>();
/** The timer pill above the message box on phones (the header has it from md up). */
const wakeups = computed(() => ({ pid: props.pid, no: props.thread.no, onTask: () => emit("view", "agents") }));
const agents = computed(() => ({ tid: props.thread.id, onOpen: () => emit("view", "agents") }));
// An agent event's handle opens that run in the 子代理 view.
const focusAgent = ref<string | null>(null);
provide(OPEN_AGENT, (handle: string) => {
  focusAgent.value = handle;
  emit("view", "agents");
});

// A reminder that fired is seen once the thread is open: clear it (it leaves 等你处理).
const active = useSubtreeActive();
const seen = useAction((tid: string) => threadActions.clearReminder(tid), { invalidate: () => [keys.threads(props.pid), keys.thread(props.thread.id)] });
watch(
  [() => props.thread.reminded_at, active] as const,
  ([at, on]) => on && at && !seen.isPending.value && seen.mutate(props.thread.id),
  { immediate: true },
);

// The plan card above the message box: folded or not is remembered per thread; without a choice
// phones start folded and wider windows open (fold.ts).
const pane = usePane();
const planStored = ref<string | null>(null);
const planOpen = computed(() => planOpenOf(planStored.value, pane.value.pane === "compact"));
// Long plans show 7 steps; 查看更多 (show all) is remembered per thread too (off by default).
const planAllKey = (tid: string) => `at:plan-all:${tid}`;
const planAll = ref(false);
watch(
  () => props.thread.id,
  (tid) => {
    planStored.value = readLocal(planOpenKey(tid));
    planAll.value = readLocal(planAllKey(tid)) === "1";
  },
  { immediate: true },
);
function setPlanAll(all: boolean) {
  planAll.value = all;
  writeLocal(planAllKey(props.thread.id), all ? "1" : null);
}
function setPlanOpen(open: boolean) {
  planStored.value = planOpenValue(open);
  writeLocal(planOpenKey(props.thread.id), planStored.value);
}
</script>

<template>
  <DetailHeader :thread="thread" :compact="layout !== 'page'" :expand="expand" :full-href="fullHref" :nav="nav" :closable="closable" @back="emit('back')" @close="emit('close')" @view="(v) => emit('view', v)" />
  <SubthreadStrip :pid="pid" :thread="thread" />
  <ChatViewport :cid="thread.id" :lead="leadOf(thread)?.name">
    <div :class="cn('at-reading flex min-w-0 flex-col px-5 pb-6 pt-5', layout === 'page' && 'page-sm:px-6 page-sm:pt-8')">
      <ThreadChat :pid="pid" :thread="thread" :compact="layout !== 'page'" />
    </div>
  </ChatViewport>
  <div v-if="thread.main_tasks.length" :class="cn('hide-on-short-keyboard at-reading shrink-0 pb-2', layout === 'page' ? 'px-3 page-sm:px-6' : 'px-4')" data-plan-dock>
    <PlanChecklist :steps="thread.main_tasks" :open="planOpen" :show-all="planAll" list-class="max-h-[min(40vh,280px)]" @update:open="setPlanOpen" @update:show-all="setPlanAll" />
  </div>
  <ComposerTop :cid="thread.id" :wakeups="wakeups" :agents="agents" :class="cn('at-reading', layout === 'page' ? 'px-3 page-sm:px-6' : 'px-4')" />
  <LeadComposer :pid="pid" :thread="thread" :class="cn('at-reading', layout === 'page' ? 'px-3 pb-3 page-sm:px-6 page-sm:pb-5' : 'px-4 pb-4')" />
  <ThreadViewDialog :pid="pid" :thread="thread" :view="view" :focus-agent="focusAgent" @view="(v) => emit('view', v)" @focused="focusAgent = null" />
</template>
