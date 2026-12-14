<script lang="ts">
/** The one open row of the page: opening another closes it. */
let closeOpen: (() => void) | null = null;
</script>

<script setup lang="ts">
// Swipe actions around a list row (#107 design §4 滑动操作): wrap a ListRow, give the buttons revealed by a left swipe
// (`trailing`, first = the full-swipe action) and by a right swipe (`leading`). iOS shows the buttons and a full swipe
// runs the first; Android shows the first action of the side behind the row and runs it past 35% (pass the same
// action on both sides, as Material does). Touch and pen only (a mouse keeps the row's own menu). Emits `action`
// with the key; one row is open at a time and a tap elsewhere closes it. The maths are lib/swipe.ts.
//
//   <SwipeRow :trailing="[{ key: 'archive', label: '归档', icon: Archive, color: '#8E8E93' }]" @action="run">
//     <ListRow … />
//   </SwipeRow>
import { haptic } from "@/lib/haptics";
import { prefersReducedMotion } from "@/lib/motion";
import { usePlatform } from "@/lib/platform";
import { actionWidth, swipeArmed, swipeCanStart, swipeEnd, swipeOffset } from "@/lib/swipe";
import type { Component } from "vue";
import { computed, onBeforeUnmount, ref } from "vue";

export interface SwipeAction {
  key: string;
  label: string;
  ariaLabel?: string;
  icon?: Component;
  /** Background of the button (a CSS colour). */
  color: string;
  /** Whether a full swipe runs this action (read on the side's first action; default true). */
  fullSwipe?: boolean;
}

const props = withDefaults(defineProps<{ trailing?: SwipeAction[]; leading?: SwipeAction[]; disabled?: boolean }>(), { trailing: () => [], leading: () => [] });
const emit = defineEmits<{ action: [key: string] }>();
const { platform } = usePlatform();
const root = ref<HTMLElement | null>(null);
const offset = ref(0);
const dragging = ref(false);
const snapping = ref(false);
const armed = ref(false);
const sides = computed(() => ({ leading: props.leading.length, trailing: props.trailing.length }));
const shown = computed(() => (offset.value < 0 ? "trailing" : offset.value > 0 ? "leading" : null));
const canFull = (side: "leading" | "trailing") => Boolean(props[side][0]) && props[side][0].fullSwipe !== false;
const noFull = computed(() => (shown.value ? !canFull(shown.value) : !canFull("trailing")));

function close(snap = false) {
  if (snap && offset.value && typeof requestAnimationFrame === "function") {
    snapping.value = true;
    requestAnimationFrame(() => (snapping.value = false));
  }
  offset.value = 0;
  if (closeOpen === close) closeOpen = null;
  document.removeEventListener("pointerdown", onOutside, true);
  document.removeEventListener("scroll", onScroll, true);
}
/** Open, a press anywhere else (the search field, blank space, another row) closes it. */
function onOutside(e: PointerEvent) {
  if (!root.value?.contains(e.target as Node)) close();
}
/** Scrolling an ancestor container (the list or sheet body) closes the open row. */
function onScroll(e: Event) {
  const t = e.target;
  if (t === document || (t instanceof Node && root.value && t.contains(root.value))) close();
}
function stayOpen(at: number) {
  offset.value = at;
  closeOpen = close;
  document.addEventListener("pointerdown", onOutside, true);
  document.addEventListener("scroll", onScroll, true);
}
function cancel() {
  start = null;
  dragging.value = armed.value = false;
  close();
}

const SLOP = 8;
let start: { x: number; y: number; base: number; id: number } | null = null;
let samples: { t: number; x: number }[] = [];
let swiped = false;

function onDown(e: PointerEvent) {
  if (props.disabled || e.pointerType === "mouse" || !e.isPrimary || !swipeCanStart(e.clientX)) return;
  if (closeOpen && closeOpen !== close) closeOpen();
  start = { x: e.clientX, y: e.clientY, base: offset.value, id: e.pointerId };
  samples = [{ t: e.timeStamp, x: e.clientX }];
  swiped = false;
}
function onMove(e: PointerEvent) {
  if (!start || e.pointerId !== start.id) return;
  // Disabled mid-swipe (a long press turned into a row drag): put the row back.
  if (props.disabled) return cancel();
  const dx = e.clientX - start.x;
  const dy = e.clientY - start.y;
  if (!dragging.value) {
    if (Math.abs(dy) > SLOP && Math.abs(dy) > Math.abs(dx)) {
      start = null;
      if (offset.value) close();
      return;
    }
    if (Math.abs(dx) <= SLOP) return;
    dragging.value = swiped = true;
    try {
      root.value?.setPointerCapture?.(e.pointerId);
    } catch {
      /* the pointer is gone already: the row still follows the moves it gets */
    }
  }
  samples = [...samples.slice(-4), { t: e.timeStamp, x: e.clientX }];
  offset.value = swipeOffset(start.base, dx, sides.value);
  const side = offset.value < 0 ? "trailing" : "leading";
  const now = offset.value !== 0 && swipeArmed(platform, offset.value, width(), canFull(side), sides.value[side]);
  if (now !== armed.value && (armed.value = now)) haptic("light");
}
function onUp() {
  if (!start) return;
  start = null;
  if (!dragging.value) return;
  dragging.value = false;
  armed.value = false;
  const first = samples[0];
  const last = samples.at(-1)!;
  const vx = last.t > first.t ? (last.x - first.x) / (last.t - first.t) : 0;
  const side = offset.value < 0 ? "trailing" : "leading";
  const end = swipeEnd(platform, offset.value, vx, width(), sides.value, canFull(side));
  if ("run" in end) return run(end.run);
  if ("open" in end) stayOpen(end.open);
  else close();
}
function run(side: "leading" | "trailing") {
  const action = props[side][0];
  const reduce = prefersReducedMotion();
  if (!reduce) offset.value = side === "trailing" ? -width() : width();
  haptic("success");
  setTimeout(() => {
    close();
    emit("action", action.key);
  }, reduce ? 0 : 220);
}
function pick(a: SwipeAction) {
  haptic("success");
  close(a.key === "more");
  emit("action", a.key);
}
/** A tap on an open row (or the end of a swipe) closes it instead of opening the row. */
function onClickCapture(e: MouseEvent) {
  if ((e.target as Element).closest(".at-swipe-acts") || (!swiped && offset.value === 0)) return;
  e.preventDefault();
  e.stopPropagation();
  swiped = false;
  close();
}
const width = () => root.value?.offsetWidth ?? 0;
onBeforeUnmount(() => close());
</script>

<template>
  <div
    ref="root"
    class="at-swipe"
    :class="[shown && `shows-${shown}`, { 'is-dragging': dragging, 'is-snapping': snapping, 'is-armed': armed, 'is-no-full': noFull }]"
    @pointerdown="onDown"
    @pointermove="onMove"
    @pointerup="onUp"
    @pointercancel="onUp"
    @click.capture="onClickCapture"
  >
    <div v-for="side in (['leading', 'trailing'] as const)" v-show="shown === side" :key="side" class="at-swipe-acts" :class="`is-${side}`" :aria-hidden="shown !== side || undefined">
      <button
        v-for="a in props[side]"
        :key="a.key"
        type="button"
        :aria-label="a.ariaLabel ?? a.label"
        :style="{ background: a.color, width: `${actionWidth(props[side].length)}px` }"
        @click.stop="pick(a)"
      >
        <component :is="a.icon" v-if="a.icon" aria-hidden="true" class="size-[1.4em]" />
        {{ a.label }}
      </button>
    </div>
    <div class="at-swipe-row" :style="offset ? { transform: `translateX(${offset}px)` } : undefined"><slot /></div>
  </div>
</template>

<style>
.at-swipe { position: relative; overflow: hidden; touch-action: pan-y; }
.at-swipe-row { position: relative; z-index: 1; transition: transform var(--motion-settle) var(--ease-push); }
.at-swipe.shows-trailing .at-swipe-row,
.at-swipe.shows-leading .at-swipe-row { background: var(--swipe-bg, hsl(var(--panel))); }
/* Android rows are transparent; the moving one gets the page's colour so the actions underneath stay hidden. */
[data-platform="android"] .at-swipe-row { background: hsl(var(--background)); }
[data-platform="android"] .at-swipe.shows-trailing .at-swipe-row,
[data-platform="android"] .at-swipe.shows-leading .at-swipe-row { background: var(--swipe-bg, hsl(var(--background))); }
.at-swipe.is-dragging .at-swipe-row,
.at-swipe.is-snapping .at-swipe-row { transition: none; }
.at-swipe-acts { position: absolute; inset-block: 0; display: flex; }
.at-swipe-acts.is-trailing { right: 0; flex-direction: row-reverse; }
.at-swipe-acts.is-leading { left: 0; }
.at-swipe-acts button { display: flex; flex-direction: column; align-items: center; justify-content: center; gap: 4px; overflow: hidden; white-space: nowrap; color: #fff; font-size: 0.75rem; font-weight: 500; transition: width var(--motion-fade); }
/* iOS full swipe: the first button fills the row. */
.at-swipe.is-armed .at-swipe-acts { inset-inline: 0; }
.at-swipe.is-armed .at-swipe-acts button:first-child { flex: 1; }
html:not([data-platform="android"]) .at-swipe.is-armed .at-swipe-acts.is-trailing button:first-child { align-items: flex-end; padding-right: 24px; }
html:not([data-platform="android"]) .at-swipe.is-armed .at-swipe-acts.is-leading button:first-child { align-items: flex-start; padding-left: 24px; }
.at-swipe.is-armed .at-swipe-acts button:not(:first-child) { display: none; }
/* Android: the side's first action spans the row behind it (when full swipe is enabled). */
[data-platform="android"] .at-swipe:not(.is-no-full) .at-swipe-acts { inset-inline: 0; }
[data-platform="android"] .at-swipe:not(.is-no-full) .at-swipe-acts button { flex: 1; flex-direction: row; justify-content: flex-start; gap: 10px; padding: 0 24px; font-size: 0.875rem; }
[data-platform="android"] .at-swipe:not(.is-no-full) .at-swipe-acts.is-trailing button { justify-content: flex-end; }
[data-platform="android"] .at-swipe:not(.is-no-full) .at-swipe-acts button:not(:first-child) { display: none; }
[data-platform="android"] .at-swipe.is-armed .at-swipe-acts button { filter: brightness(1.15); }
</style>
