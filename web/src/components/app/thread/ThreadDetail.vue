<script setup lang="ts">
// One task (任务详情), progress first: the header, then TaskOverview (status, goal, blocker, milestone,
// waiting cards, steps, deliverables & PRs, execution runs) with "和组长直接说" folded at the bottom. Once expanded
// (remembered in localStorage, or auto-opened by ?msg= / answered ?card=), the full lead chat and composer take the
// body with a compact TaskBrief docked on top. 子代理 / 交付物 / 成员 open in a dialog over either view.
import { computed, nextTick, provide, ref, watch } from "vue";
import { useRoute, useRouter } from "vue-router";
import { threads as threadActions } from "@/api/actions";
import { useAction } from "@/api/mutations";
import { keys } from "@/api/queries";
import type { ThreadView } from "@/api/views";
import { useSubtreeActive } from "@/lib/active";
import { questionAnchor, reveal } from "@/lib/jump";
import { matches } from "@/lib/media";
import { readLocal, writeLocal } from "@/lib/persist";
import { leadOf } from "@/lib/present";
import { cn } from "@/lib/utils";
import { OPEN_AGENT } from "../agents/agents";
import { useProjectWaitingItems } from "../cards/waiting";
import ChatViewport from "../outline/ChatViewport.vue";
import ComposerTop from "../outline/ComposerTop.vue";
import type { ThreadViewId } from "../threadMenu";
import ThreadViewDialog from "../threadviews/ThreadViewDialog.vue";
import { useChatOpen } from "./chatOpen";
import DetailHeader from "./DetailHeader.vue";
import type { ExpandLink, ThreadNav } from "./detail";
import LeadComposer from "./LeadComposer.vue";
import SubthreadStrip from "./SubthreadStrip.vue";
import TaskBrief from "./TaskBrief.vue";
import TaskChatBar from "./TaskChatBar.vue";
import TaskOverview from "./TaskOverview.vue";
import ThreadChat from "./ThreadChat.vue";

const props = withDefaults(
  defineProps<{
    pid: string;
    thread: ThreadView;
    /** The view open over the detail. */
    view: ThreadViewId | null;
    /** Expand (panel → full page) or collapse (full page → panel); omitted where it would do nothing. */
    expand?: ExpandLink;
    /** Where the full page is, for the ⋯ menu (panel only). */
    fullHref?: string;
    /** `page`: the full-page view, centered at reading width. */
    layout?: "panel" | "page";
    /** 上一个 / 下一个任务 in the list the user came from. */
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

// Long plans show 7 steps; 查看更多 (show all) is remembered per thread (off by default).
const planOpen = ref(false);
const planAllKey = (tid: string) => `at:plan-all:${tid}`;
const planAll = ref(false);
watch(
  () => props.thread.id,
  (tid) => {
    planOpen.value = false;
    planAll.value = readLocal(planAllKey(tid)) === "1";
  },
  { immediate: true },
);
function setPlanAll(all: boolean) {
  planAll.value = all;
  writeLocal(planAllKey(props.thread.id), all ? "1" : null);
}

const route = useRoute();
const router = useRouter();
const renaming = ref(false);
const isMine = () => active.value && (route.params.no === undefined || Number(route.params.no) === props.thread.no);
const chat = useChatOpen(() => props.thread.id, isMine);
function openChat() {
  chat.set(true);
  // Straight to typing on pointer devices; on touch screens the keyboard would cover the chat just opened.
  if (matches("(hover: hover) and (pointer: fine)")) {
    void nextTick(() => document.getElementById(`lead-${props.thread.id}`)?.focus());
  }
}

// ?card=<id> while chat is folded: reveal the card inside TaskOverview if it is an active waiting item;
// otherwise unfold chat (one-off) so ThreadChat's useJumpQuery can scroll to the answered card and explain.
const projectWaiting = useProjectWaitingItems(() => props.pid);
watch(
  () => [isMine(), chat.open.value, route.query.card, projectWaiting.loading.value, projectWaiting.items.value.length] as const,
  async ([mine, open, card, waitingLoading]) => {
    if (!mine || open || typeof card !== "string") return;
    await nextTick();
    if (route.query.card !== card) return;
    const el = document.getElementById(questionAnchor(card));
    if (el) {
      const query = { ...route.query };
      delete query.card;
      await router.replace({ query });
      reveal(el);
      return;
    }
    if (!waitingLoading && route.query.card === card) chat.set(true, false);
  },
  { immediate: true },
);
</script>

<template>
  <DetailHeader
    v-model:renaming="renaming"
    :thread="thread"
    :compact="layout !== 'page'"
    title-below
    :short="!chat.open.value"
    :expand="expand"
    :full-href="fullHref"
    :nav="nav"
    :closable="closable"
    @back="emit('back')"
    @close="emit('close')"
    @view="(v) => emit('view', v)"
    @outline="chat.open.value || chat.set(true, false)"
  />
  <SubthreadStrip :pid="pid" :thread="thread" />
  <template v-if="!chat.open.value">
    <TaskOverview
      v-model:renaming="renaming"
      :show-all="planAll"
      :pid="pid"
      :thread="thread"
      :page="layout === 'page'"
      @update:show-all="setPlanAll"
      @view="(v) => emit('view', v)"
      @chat="openChat"
    />
    <TaskChatBar :thread="thread" :page="layout === 'page'" @open="openChat" />
  </template>
  <template v-else>
    <TaskBrief
      v-model:renaming="renaming"
      v-model:open="planOpen"
      :show-all="planAll"
      :thread="thread"
      :page="layout === 'page'"
      @update:show-all="setPlanAll"
      @progress="chat.set(false)"
    />
    <ChatViewport :cid="thread.id" :lead="leadOf(thread)?.name">
      <div :class="cn('at-reading flex min-w-0 flex-col px-5 pb-6 pt-5', layout === 'page' && 'page-sm:px-6 page-sm:pt-8')">
        <ThreadChat :pid="pid" :thread="thread" :compact="layout !== 'page'" />
      </div>
    </ChatViewport>
    <ComposerTop :cid="thread.id" :pid="thread.project_id" :wakeups="wakeups" :agents="agents" :class="cn('at-reading', layout === 'page' ? 'px-3 page-sm:px-6' : 'px-4')" />
    <LeadComposer :pid="pid" :thread="thread" :class="cn('at-reading', layout === 'page' ? 'px-3 pb-3 page-sm:px-6 page-sm:pb-5' : 'px-4 pb-4')" />
  </template>
  <ThreadViewDialog :pid="pid" :thread="thread" :view="view" :focus-agent="focusAgent" @view="(v) => emit('view', v)" @focused="focusAgent = null" />
</template>
