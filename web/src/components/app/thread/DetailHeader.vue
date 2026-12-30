<script setup lang="ts">
import { $t } from "@/i18n";
/**
 * The open thread's top bar in capsules (like the Claude app): a round ‹ back to the list; a
 * centred capsule with the status mark (blue spinner working, pulsing orange dot waiting, dashed
 * ring paused, ✓ done, ✕ failed), "#12 标题" (double-click renames in place) and the plan "2/7";
 * a right capsule with the node status and ✓ (标记为已解决) and ⋯ (the thread menu, with its
 * shortcuts); then expand and close where they apply. Phones get MobileThreadBar instead.
 */
import { ChevronLeft, Maximize2, Minimize2, X } from "lucide-vue-next";
import { computed } from "vue";
import type { ThreadView } from "@/api/views";
import BrowserEntry from "@/components/browser/BrowserEntry.vue";
import IconButton from "@/components/common/IconButton.vue";
import { useSubtreeActive } from "@/lib/active";
import { ctxThread } from "@/lib/contextAttrs";
import { useSingleColumn } from "@/components/shell/nav";
import { threadLook } from "@/lib/present";
import { mainProgress, threadMark } from "@/lib/threadList";
import NodeStatus from "../NodeStatus.vue";
import OutlineButton from "../outline/OutlineButton.vue";
import ResolveButton from "../ResolveButton.vue";
import AgentsPill from "../agents/AgentsPill.vue";
import WakeupButton from "../schedules/WakeupButton.vue";
import ThreadMark from "../ThreadMark.vue";
import InlineTitle from "@/components/common/InlineTitle.vue";
import { useRenameThread } from "../rename";
import ThreadMenu from "../ThreadMenu.vue";
import type { ThreadViewId } from "../threadMenu";
import type { ExpandLink, ThreadNav } from "./detail";
import MobileThreadBar from "./MobileThreadBar.vue";
import ThreadCapsule from "./ThreadCapsule.vue";

const props = withDefaults(
  defineProps<{
    thread: ThreadView;
    expand?: ExpandLink;
    fullHref?: string;
    nav?: ThreadNav;
    closable?: boolean;
    compact?: boolean;
    /** True when the page renders TaskTitle below the bar (ThreadDetail). */
    titleBelow?: boolean;
    /** Phone capsule omits the title while TaskOverview shows TaskTitle below. */
    short?: boolean;
  }>(),
  {
    expand: undefined,
    fullHref: undefined,
    nav: undefined,
    closable: true,
    compact: false,
    titleBelow: false,
    short: false,
  },
);
const emit = defineEmits<{ back: []; close: []; view: [view: ThreadViewId]; outline: [] }>();
const renaming = defineModel<boolean>("renaming", { default: false });
const active = useSubtreeActive();
const phone = useSingleColumn();
const look = computed(() => threadLook(props.thread));
const mark = computed(() => threadMark(props.thread));
const progress = computed(() => mainProgress(props.thread));
const rename = useRenameThread(() => props.thread);
const PILL = "border border-border bg-panel shadow-[0_1px_2px_rgba(0,0,0,0.05)]";
</script>

<template>
  <MobileThreadBar v-if="phone" :thread="thread" :full-href="fullHref" :nav="nav" :short="short" @back="emit('back')" @view="(v) => emit('view', v)" />
  <header v-else :class="['flex h-14 shrink-0 items-center border-b border-border px-2.5', compact ? 'gap-1' : 'gap-2']">
    <el-tooltip :content="$t('任务列表')" placement="bottom" :show-after="300" :hide-after="0" :disabled="!active" effect="dark" :show-arrow="false">
      <button
        type="button"
        :aria-label="$t('返回任务列表')"
        :class="[PILL, 'flex size-9 shrink-0 items-center justify-center rounded-full text-foreground/80 hover:bg-raised']"
        @click="emit('back')"
      >
        <ChevronLeft class="size-[18px]" :stroke-width="1.9" />
      </button>
    </el-tooltip>
    <div :class="['flex min-w-0 flex-1', !titleBelow && 'justify-center']">
      <div
        :class="[PILL, 'flex h-9 min-w-0 max-w-full shrink-0 items-center gap-2 rounded-full pl-3 pr-3.5', compact && titleBelow && '[&_[data-progress]]:hidden']"
        :title="$t('#{no} {title} · {label}{n}', { no: thread.no, title: thread.title, label: look.label, n: progress ? $t(' · 步骤 {label}', { label: progress.label }) : '' })"
        data-capsule="title"
        v-bind="ctxThread(thread)"
      >
        <template v-if="renaming && !titleBelow">
          <ThreadMark :thread="thread" :mark="mark" class="!mt-0" />
          <InlineTitle :value="thread.title" :label="$t('重命名 #{no}', { no: thread.no })" @save="rename.mutate" @done="renaming = false" />
        </template>
        <ThreadCapsule v-else :thread="thread" :short="titleBelow || short" @rename="renaming = true" />
      </div>
    </div>
    <span class="contents" @click.capture="emit('outline')"><OutlineButton :cid="thread.id" /></span>
    <WakeupButton :pid="thread.project_id" :no="thread.no" :compact="compact" @task="emit('view', 'agents')" />
    <BrowserEntry :cid="thread.id" :pid="thread.project_id" place="header" />
    <AgentsPill :tid="thread.id" place="header" :compact="compact" @open="emit('view', 'agents')" />
    <div :class="[PILL, 'flex h-9 shrink-0 items-center gap-0.5 rounded-full pl-2.5 pr-0.5 [&_button]:rounded-full']" data-capsule="actions">
      <span class="mr-1 flex"><NodeStatus :thread="thread" /></span>
      <span class="max-sm:hidden"><ResolveButton :thread="thread" /></span>
      <ThreadMenu
        :thread="thread"
        :full-href="fullHref"
        :nav="nav"
        with-views
        shortcuts
        @view="(v) => emit('view', v)"
        @rename="renaming = true"
        @deleted="emit('back')"
      />
    </div>
    <IconButton v-if="expand" :label="expand.label" :to="expand.to" class="max-sm:hidden">
      <Minimize2 v-if="expand.collapse" :stroke-width="1.8" />
      <Maximize2 v-else :stroke-width="1.8" />
    </IconButton>
    <IconButton v-if="closable" :label="$t('关闭')" class="-ml-1" @click="emit('close')"><X :stroke-width="1.8" /></IconButton>
  </header>
</template>
