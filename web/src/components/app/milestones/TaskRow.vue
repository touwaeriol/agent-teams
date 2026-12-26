<script setup lang="ts">
// One task of a milestone: number, title, state, and the line under it (milestones.taskLine), with its PR and deliverables.
// Its menu: a right click (Shift+F10), or the ⋯ that shows on hover and always on touch screens. The round mark turns
// into a checkbox on hover and while picking. By touch: a left swipe as in ThreadList, a long press starts picking.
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
const line = computed(() => taskLine(props.thread, props.waiting));
const deliverables = computed(() => deliverableCount(props.thread));
const picked = computed(() => list.isPicked(props.thread.no));
const renaming = computed(() => list.renaming.value === props.thread.no);
const rename = useRenameThread(() => props.thread);
const swipes = computed(() => threadSwipeActions(props.thread));
const LINE_TONE: Record<TaskLine["tone"], string> = { normal: "text-muted-foreground", warn: "text-warn", bad: "text-bad" };
const TAG = "inline-flex h-[18px] shrink-0 items-center gap-1 rounded border bg-raised/60 px-1.5 text-[11px] leading-none text-muted-foreground";
const LINE = "at-wrap line-clamp-2 pl-6 text-xs leading-[18px]";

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
      <div v-if="renaming" class="flex min-w-0 flex-1 flex-col gap-1 py-2 pl-3.5">
        <span class="flex min-w-0 items-center gap-2">
          <ThreadMark :thread="thread" :mark="threadMark(thread)" class="!mt-0" />
          <span class="shrink-0 font-mono text-xs text-muted-foreground">#{{ thread.no }}</span>
          <InlineTitle :value="thread.title" :label="$t('重命名 #{no}', { no: thread.no })" @save="rename.mutate" @done="list.renaming.value = null" />
        </span>
        <span :class="cn(LINE, LINE_TONE[line.tone])">{{ line.text }}</span>
      </div>
      <button
        v-else
        type="button"
        class="flex min-w-0 flex-1 flex-col gap-1 py-2.5 pl-3.5 text-left focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring"
        :data-task-row="thread.no"
        @mousedown.shift.prevent="($event.currentTarget as HTMLElement).focus()"
        @click="list.click(thread, $event, pointer === 'touch')"
      >
        <span class="flex w-full min-w-0 items-center gap-2">
          <ThreadMark :thread="thread" :mark="threadMark(thread)" :class="cn('!mt-0', list.selectable() && 'group-hover/task:invisible touch:group-hover/task:visible', list.picking.value && '!invisible')" />
          <span class="shrink-0 font-mono text-xs text-muted-foreground">#{{ thread.no }}</span>
          <Pin v-if="thread.pinned_at" class="size-3 shrink-0 rotate-45 text-muted-foreground" :stroke-width="2" :aria-label="$t('已置顶')" />
          <span :class="cn('min-w-0 flex-1 truncate text-[13.5px] font-medium', isDone(thread) && 'text-foreground/80')">{{ thread.title }}</span>
          <span v-if="thread.pr_number && !compact" :class="cn(TAG, 'font-mono single:hidden')"><GitPullRequest class="size-2.5" :stroke-width="2" />PR #{{ thread.pr_number }}</span>
          <span v-if="deliverables" :class="TAG" :title="$t('{n} 个交付物', { n: deliverables })">
            <Package class="size-2.5" :stroke-width="2" />{{ deliverables }}<span v-if="!compact" class="single:hidden">{{ $t("个交付物") }}</span>
          </span>
          <span :class="cn('shrink-0 text-xs font-medium', taskTone(thread).text)">{{ threadLook(thread).label }}</span>
        </span>
        <span :class="cn(LINE, LINE_TONE[line.tone])" :title="line.text">{{ line.text }}</span>
      </button>
      <SelectMark
        v-if="list.selectable() && !renaming"
        :state="picked ? 'all' : 'none'"
        :label="$t('选择 #{no}', { no: thread.no })"
        tabindex="-1"
        :class="['absolute left-1.5 top-1 opacity-0', list.picking.value ? 'opacity-100' : 'touch:hidden group-hover/task:opacity-100']"
        @click="list.toggle(thread.no)"
      />
      <span class="flex w-9 shrink-0 justify-center pt-1">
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
