<script setup lang="ts">
// Shared Run Detail Drawer: right-side el-drawer on desktop, full-screen drawer on mobile.
// Shared between Thread 子代理 panel (AgentsView.vue) and Office (/projects/:pid/office).
// `inline`: no drawer, the same panel fills its parent (the office's side column); 关闭 only emits close.
import { $t } from "@/i18n";
import { ElDrawer } from "element-plus";
import { ArrowDown, ArrowUp, ChevronLeft, X } from "lucide-vue-next";
import { computed, ref, watch } from "vue";
import { threads as threadActions } from "@/api/actions";
import { useAction } from "@/api/mutations";
import { keys } from "@/api/queries";
import type { QuestionView } from "@/api/views";
import ConfirmAction from "@/components/common/ConfirmAction.vue";
import { useMountOnce } from "@/lib/mountOnce";
import { useSheetForm } from "@/lib/sheet";
import AgentOutputBody, { type RunDrawerTab } from "./AgentOutputBody.vue";
import type { AgentRun, AgentRunDetail } from "./agents";

const props = withDefaults(
  defineProps<{
    tid: string;
    handle: string | null;
    title?: string;
    pid?: string;
    threadNo?: number | null;
    focusMessage?: boolean;
    initialTab?: RunDrawerTab;
    showThreadLink?: boolean;
    waitingQuestion?: QuestionView | null;
    runs?: AgentRun[];
    inline?: boolean;
  }>(),
  {
    title: undefined,
    pid: undefined,
    threadNo: null,
    focusMessage: false,
    initialTab: "timeline",
    showThreadLink: false,
    waitingQuestion: null,
    runs: () => [],
    inline: false,
  },
);

const emit = defineEmits<{
  close: [];
  select: [target: { tid: string; handle: string; title?: string; threadNo?: number | null }];
}>();

const activeTarget = ref<{ tid: string; handle: string; title?: string; threadNo?: number | null } | null>(null);
watch(
  () => [props.tid, props.handle, props.title, props.threadNo] as const,
  ([tid, handle, title, threadNo]) => {
    activeTarget.value = handle ? { tid, handle, title, threadNo } : null;
  },
  { immediate: true },
);

const open = computed({
  get: () => activeTarget.value !== null,
  set: (o: boolean) => {
    if (!o) {
      activeTarget.value = null;
      emit("close");
    }
  },
});

const form = useSheetForm();
const isDesktop = computed(() => form.value === "dialog");
const drawerMounted = useMountOnce(() => open.value);

function close() {
  if (props.inline) emit("close");
  else open.value = false;
}

// The drawer, or a plain column when inline (same panel inside).
const wrap = computed(() =>
  props.inline
    ? { is: "div", attrs: { class: "flex h-full min-h-0 flex-col overflow-hidden", "data-agent-output-inline": "" } }
    : {
        is: ElDrawer,
        attrs: {
          modelValue: open.value,
          "onUpdate:modelValue": (v: boolean) => (open.value = v),
          direction: "rtl",
          size: isDesktop.value ? "min(620px, 94vw)" : "100%",
          withHeader: false,
          appendToBody: true,
          class: "at-agent-output at-agent-drawer",
        },
      },
);

const curIndex = computed(() => {
  const t = activeTarget.value;
  if (!t || !props.runs.length) return -1;
  return props.runs.findIndex((r) => r.handle === t.handle && (!r.thread_id || r.thread_id === t.tid));
});
const prevRun = computed(() => (curIndex.value > 0 ? props.runs[curIndex.value - 1] : null));
const nextRun = computed(() => (curIndex.value >= 0 && curIndex.value < props.runs.length - 1 ? props.runs[curIndex.value + 1] : null));

function pickRun(target: { tid: string; handle: string; title?: string; threadNo?: number | null }) {
  activeTarget.value = target;
  emit("select", target);
}
function stepRun(r: AgentRun | null) {
  if (!r) return;
  pickRun({ tid: r.thread_id || props.tid, handle: r.handle, title: r.title, threadNo: r.thread_no ?? props.threadNo });
}

const cancelling = ref<AgentRunDetail | null>(null);
const cancelOpen = computed({
  get: () => cancelling.value !== null,
  set: (v: boolean) => v || (cancelling.value = null),
});
const cancelAction = useAction(
  (r: { tid: string; handle: string }) => threadActions.cancelAgent(r.tid, r.handle),
  {
    invalidate: () => {
      const tid = activeTarget.value?.tid ?? props.tid;
      return [
        keys.agents(tid),
        ...(activeTarget.value ? [keys.agent(tid, activeTarget.value.handle)] : []),
        ...(props.pid ? [keys.office(props.pid), keys.projectAllAgents(props.pid)] : []),
      ];
    },
    success: $t("已取消"),
  },
);
</script>

<template>
  <component :is="wrap.is" v-if="inline ? activeTarget : drawerMounted" v-bind="wrap.attrs">
    <div v-if="activeTarget" class="flex h-full min-h-0 flex-col overflow-hidden bg-panel">
      <header class="flex shrink-0 items-start justify-between gap-3 px-4 pb-2 pt-3.5">
        <div class="flex min-w-0 flex-1 flex-col gap-0.5">
          <div class="flex items-center gap-2">
            <button
              v-if="!isDesktop && !inline"
              type="button"
              class="-ml-1 inline-flex h-7 items-center gap-0.5 rounded-md px-1.5 text-xs font-medium text-muted-foreground hover:bg-raised hover:text-foreground"
              @click="close"
            >
              <ChevronLeft class="size-4" />{{ $t("返回") }}
            </button>
            <span class="font-mono text-sm font-bold text-brand">
              <template v-if="activeTarget.threadNo">#{{ activeTarget.threadNo }} / </template>{{ activeTarget.handle }}
            </span>
          </div>
          <h2 v-if="activeTarget.title" class="at-wrap m-0 text-[15px] font-semibold leading-snug text-foreground">
            {{ activeTarget.title }}
          </h2>
        </div>

        <div class="flex shrink-0 items-center gap-1">
          <button
            v-if="runs.length > 1"
            type="button"
            :disabled="!prevRun"
            :aria-label="$t('上一个子代理')"
            class="flex size-7 items-center justify-center rounded-md border text-muted-foreground hover:bg-raised disabled:opacity-35"
            @click="stepRun(prevRun)"
          >
            <ArrowUp class="size-3.5" />
          </button>
          <button
            v-if="runs.length > 1"
            type="button"
            :disabled="!nextRun"
            :aria-label="$t('下一个子代理')"
            class="flex size-7 items-center justify-center rounded-md border text-muted-foreground hover:bg-raised disabled:opacity-35"
            @click="stepRun(nextRun)"
          >
            <ArrowDown class="size-3.5" />
          </button>
          <button
            v-if="isDesktop || inline"
            type="button"
            :aria-label="$t('关闭')"
            class="flex size-7 items-center justify-center rounded-md text-muted-foreground hover:bg-raised hover:text-foreground"
            data-agent-output-close
            @click="close"
          >
            <X class="size-4" />
          </button>
        </div>
      </header>

      <AgentOutputBody
        :key="`${activeTarget.tid}:${activeTarget.handle}`"
        :tid="activeTarget.tid"
        :handle="activeTarget.handle"
        :pid="pid"
        :thread-no="activeTarget.threadNo"
        :waiting-question="waitingQuestion"
        :focus-message="focusMessage"
        :initial-tab="initialTab"
        :show-thread-link="showThreadLink"
        @close="close"
        @cancel="(r) => (cancelling = r)"
        @select-run="pickRun"
      />
    </div>
  </component>

  <ConfirmAction
    v-model:open="cancelOpen"
    :title="$t('取消 {name}？', { name: cancelling?.handle ?? '' })"
    :description="$t('子代理会停下，组长会收到取消结果。')"
    :confirm-label="$t('取消子代理')"
    @confirm="cancelling && cancelAction.mutate({ tid: activeTarget?.tid ?? tid, handle: cancelling.handle })"
  />
</template>

<style>
.el-drawer.at-agent-drawer > .el-drawer__body {
  padding: 0;
  display: flex;
  flex-direction: column;
  overflow: hidden;
}
</style>
