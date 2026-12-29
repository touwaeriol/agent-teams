<script setup lang="ts">
// One task of a milestone: number, title, state, and the line under it (milestones.taskLine), with its PR and deliverables.
// Its menu: a right click (Shift+F10), or the ⋯ that shows on hover and always on touch screens. The round mark turns
// into a checkbox on hover and while picking. By touch: a left swipe as in ThreadList, a long press starts picking.
// Narrow (the panel, phones): the mark alone says the state, an open task's title may take two lines, a finished one is one line.
import { $t } from "@/i18n";
import { GitPullRequest, Package, Pin } from "lucide-vue-next";
import { computed } from "vue";
import type { ThreadView, WaitingItem } from "@/api/views";
import { useRenameThread } from "@/components/app/rename";
import ThreadMark from "@/components/app/ThreadMark.vue";
import ThreadMenu from "@/components/app/ThreadMenu.vue";
import { threadSwipeActions, type ThreadSwipeKey } from "@/components/app/threadSwipe";
import InlineTitle from "@/components/common/InlineTitle.vue";
import SwipeRow from "@/components/common/SwipeRow.vue";
import { ctxThread } from "@/lib/contextAttrs";
import { longPress } from "@/lib/longPress";
import { threadLook } from "@/lib/present";
import { deliverableCount, threadMark } from "@/lib/threadList";
import { cn } from "@/lib/utils";
import { isDone, taskLine, taskTone, type TaskLine } from "./milestones";
import SelectMark from "./SelectMark.vue";
import { useTaskList } from "./useTaskList";

const props = defineProps<{ thread: ThreadView; waiting?: WaitingItem; compact?: boolean }>();
const list = useTaskList();
const narrow = computed(() => props.compact || list.single.value);
const done = computed(() => isDone(props.thread));
const line = computed(() => taskLine(props.thread, props.waiting));
const deliverables = computed(() => deliverableCount(props.thread));
const picked = computed(() => list.isPicked(props.thread.no));
const renaming = computed(() => list.renaming.value === props.thread.no);
const rename = useRenameThread(() => props.thread);
const swipes = computed(() => threadSwipeActions(props.thread));
const LINE_TONE: Record<TaskLine["tone"], string> = { normal: "text-muted-foreground", warn: "text-warn", bad: "text-bad" };
const TAG = "inline-flex h-[18px] shrink-0 items-center gap-1 rounded border bg-raised/60 px-1.5 text-[11px] leading-none text-muted-foreground";
const lineLook = computed(() => cn("at-wrap text-xs", narrow.value ? "line-clamp-1 pl-[22px] leading-4" : "line-clamp-2 pl-6 leading-[18px]", LINE_TONE[line.value.tone]));
/** The checkbox takes the mark's place. */
const markLook = computed(() => cn(list.selectable() && "group-hover/task:invisible touch:group-hover/task:visible", list.picking.value && "!invisible"));

/** What pressed the row last: its click and its context menu follow that. */
let pointer = "mouse";
function press(e: PointerEvent) {
  if (renaming.value) return; // the text field's own: 粘贴, selecting
  pointer = e.pointerType;
  longPress(e, () => list.hold(props.thread));
}
function contextMenu(e: MouseEvent) {
  if (renaming.value) return;
  e.preventDefault();
  if (pointer === "touch") return; // Android's long press: picking has started already
  const r = (e.currentTarget as Element).getBoundingClientRect();
  const inside = e.clientX > r.left && e.clientX < r.right && e.clientY > r.top && e.clientY < r.bottom;
  list.openMenu(props.thread, inside ? { x: e.clientX, y: e.clientY } : { x: r.left + 36, y: r.top + 32 }); // the menu key has no point
}
</script>

<template>
  <SwipeRow :trailing="swipes" :disabled="list.picking.value || renaming" @action="(k) => list.swipe(thread, k as ThreadSwipeKey)">
    <div
      v-bind="ctxThread(thread)"
      :data-task="thread.no"
      :data-picked="picked || undefined"
      :class="cn('group/task relative flex items-start transition-colors hover:bg-raised/60 has-[[aria-expanded=true]]:bg-raised/60 touch:select-none', list.menuNo.value === thread.no && 'bg-raised/60', picked && 'bg-info/[0.09] hover:bg-info/[0.13]')"
      style="-webkit-touch-callout: none"
      @pointerdown="press"
      @contextmenu="contextMenu"
    >
      <div v-if="renaming" :class="cn('flex min-w-0 flex-1 flex-col gap-1 py-2', narrow ? 'pl-3' : 'pl-3.5')">
        <span :class="cn('flex min-w-0 items-center', narrow ? 'gap-1.5' : 'gap-2')">
          <ThreadMark :thread="thread" :mark="threadMark(thread)" class="!mt-0" />
          <span class="shrink-0 font-mono text-xs text-muted-foreground">#{{ thread.no }}</span>
          <InlineTitle :value="thread.title" :label="$t('重命名 #{no}', { no: thread.no })" @save="rename.mutate" @done="list.renaming.value = null" />
        </span>
        <span v-if="!narrow || !done" :class="lineLook">{{ line.text }}</span>
      </div>
      <button
        v-else
        type="button"
        :class="cn('flex min-w-0 flex-1 flex-col text-left focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring', narrow ? ['gap-0.5 pl-3', done ? 'py-1.5' : 'py-2'] : 'gap-1 py-2.5 pl-3.5')"
        :data-task-row="thread.no"
        @mousedown.shift.prevent="($event.currentTarget as HTMLElement).focus()"
        @click="list.click(thread, $event, pointer === 'touch')"
      >
        <span v-if="narrow" class="flex w-full min-w-0 items-start gap-1.5 leading-[19px]">
          <ThreadMark :thread="thread" :mark="threadMark(thread)" :class="markLook" />
          <span class="shrink-0 font-mono text-xs leading-[19px] text-muted-foreground">#{{ thread.no }}</span>
          <Pin v-if="thread.pinned_at" class="mt-1 size-3 shrink-0 rotate-45 text-muted-foreground" :stroke-width="2" :aria-label="$t('已置顶')" />
          <span :class="cn('min-w-0 flex-1 leading-[19px]', done ? 'truncate text-[13px] text-foreground/75' : 'at-wrap line-clamp-2 text-[13.5px] font-medium')">{{ thread.title }}</span>
          <span v-if="thread.pr_number" class="mt-[3px] shrink-0 text-muted-foreground" role="img" :title="`PR #${thread.pr_number}`" :aria-label="`PR #${thread.pr_number}`" data-task-pr><GitPullRequest class="size-3.5" :stroke-width="1.8" /></span>
          <span v-if="deliverables" class="inline-flex shrink-0 items-center gap-0.5 text-[11px] leading-[19px] text-muted-foreground" :title="$t('{n} 个交付物', { n: deliverables })"><Package class="size-3" :stroke-width="1.8" />{{ deliverables }}</span>
        </span>
        <span v-else class="flex w-full min-w-0 items-center gap-2">
          <ThreadMark :thread="thread" :mark="threadMark(thread)" :class="cn('!mt-0', markLook)" />
          <span class="shrink-0 font-mono text-xs text-muted-foreground">#{{ thread.no }}</span>
          <Pin v-if="thread.pinned_at" class="size-3 shrink-0 rotate-45 text-muted-foreground" :stroke-width="2" :aria-label="$t('已置顶')" />
          <span :class="cn('min-w-0 flex-1 truncate text-[13.5px] font-medium', done && 'text-foreground/80')">{{ thread.title }}</span>
          <span v-if="thread.pr_number" :class="cn(TAG, 'font-mono')"><GitPullRequest class="size-2.5" :stroke-width="2" />PR #{{ thread.pr_number }}</span>
          <span v-if="deliverables" :class="TAG" :title="$t('{n} 个交付物', { n: deliverables })">
            <Package class="size-2.5" :stroke-width="2" />{{ deliverables }}<span>{{ $t("个交付物") }}</span>
          </span>
          <span :class="cn('shrink-0 text-xs font-medium', taskTone(thread).text)">{{ threadLook(thread).label }}</span>
        </span>
        <span v-if="!narrow || !done" :class="lineLook" :title="line.text">{{ line.text }}</span>
      </button>
      <SelectMark
        v-if="list.selectable() && !renaming"
        :state="picked ? 'all' : 'none'"
        :label="$t('选择 #{no}', { no: thread.no })"
        tabindex="-1"
        :class="['absolute opacity-0', narrow ? ['left-1', done ? 'top-0' : 'top-0.5'] : 'left-1.5 top-1', list.picking.value ? 'opacity-100' : 'touch:hidden group-hover/task:opacity-100']"
        @click="list.toggle(thread.no)"
      />
      <span :class="cn('flex shrink-0 justify-center', narrow ? ['w-8', !done && 'pt-0.5'] : 'w-9 pt-1')">
        <ThreadMenu
          v-if="!list.picking.value"
          row
          :thread="thread"
          :selectable="list.selectable()"
          class="opacity-0 focus-within:opacity-100 group-hover/task:opacity-100 has-[[aria-expanded=true]]:opacity-100 touch:opacity-100"
          v-on="list.menuOn(thread)"
        />
      </span>
    </div>
  </SwipeRow>
</template>
