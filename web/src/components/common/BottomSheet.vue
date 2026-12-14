<script setup lang="ts">
// A sheet (design #107 §4–5): from the bottom with a medium and a large detent, dragged by the grabber
// or the title bar (and by the content once it is scrolled to the top), closed by a flick or a drag
// down; on iPad a centred form card. While open the page behind is inert, focus stays inside, Esc and
// the Android back button (lib/overlay closeTopOverlay) close it, and at the large detent the iOS page
// sinks behind it. Lives in the visible viewport (above the keyboard) and, across a hinge, in one segment.
// The layout rules and the drag maths are lib/sheet.ts; AdaptiveSheet picks this or a desktop dialog.
import { $t } from "@/i18n";
import { usePane } from "@/lib/layout";
import { useReducedMotion } from "@/lib/motion";
import { haptic } from "@/lib/haptics";
import { usePlatform } from "@/lib/platform";
import { CLOSE_SHARE, detentHeights, FIT_CLOSE_SHARE, dragHeight, releaseTarget, scrimOpacity, sheetBox, useSheetForm, velocityOf, type Detent, type SheetForm } from "@/lib/sheet";
import { X } from "lucide-vue-next";
import { computed, ref, useId, watch } from "vue";
import { useModalLayer } from "./useModalLayer";

const props = withDefaults(
  defineProps<{
    title?: string;
    description?: string;
    /** Override the form picked for the window (never "dialog": that is AdaptiveSheet's job). */
    form?: Exclude<SheetForm, "dialog">;
    /** Height follows the content (up to the large detent) instead of the detents: menus, short lists. */
    fit?: boolean;
    /** Hide the close button (the content has its own). */
    hideClose?: boolean;
    ariaLabel?: string;
    role?: "dialog" | "alertdialog";
    class?: string;
  }>(),
  { title: undefined, description: undefined, form: undefined, ariaLabel: undefined, role: "dialog", class: undefined },
);
const open = defineModel<boolean>("open", { required: true });
const detent = defineModel<Detent>("detent", { default: "medium" });
const emit = defineEmits<{ opened: []; closed: [] }>();

const { platform } = usePlatform();
const pane = usePane();
const reduced = useReducedMotion();
const autoForm = useSheetForm();
const form = computed(() => props.form ?? (autoForm.value === "dialog" ? "bottom" : autoForm.value));
const draggable = computed(() => form.value !== "card");
const titleId = useId();

const body = ref<HTMLElement | null>(null);
const box = ref({ height: 0, safeTop: 0, keyboard: false });
const dragH = ref<number | null>(null);

const detents = computed(() => detentHeights({ ...box.value, platform, pane: pane.value }));
const height = computed(() => dragH.value ?? (props.fit ? null : detents.value[detent.value]));
const panelStyle = computed(() => {
  if (!draggable.value) return undefined;
  return { height: height.value == null ? undefined : `${height.value}px`, maxHeight: `${detents.value.large}px` };
});
const scrim = computed(() => (dragH.value == null ? undefined : scrimOpacity(dragH.value, activeDetents())));
/** iOS stacks the page behind a large sheet (not in landscape, across a hinge or with reduced motion). */
const behind = computed(() => open.value && platform === "ios" && form.value === "bottom" && !props.fit && detent.value === "large" && !pane.value.short && pane.value.fold === "none" && !reduced.value);
/** Reduced motion: a fade (kept by styles/base.css via .at-fade) instead of sliding up or popping in. */
const motion = computed(() => (reduced.value ? { in: "at-fade at-fade-in", out: "at-fade at-fade-out" } : form.value === "card" ? { in: "at-sheet-pop-in", out: "at-sheet-pop-out" } : { in: "at-sheet-up-in", out: "at-sheet-up-out" }));

// Measure the box (visible viewport or segment) and the top inset the detents leave free.
let observer: ResizeObserver | null = null;
function measure(el: HTMLElement) {
  // The keyboard resizes the layer (it is the visible viewport), so this runs when it comes up or goes.
  box.value = { height: el.clientHeight, safeTop: parseFloat(getComputedStyle(el).paddingTop) || 0, keyboard: "keyboard" in document.documentElement.dataset };
}
const { mounted, zIndex, layer, panel, close, onLeft } = useModalLayer(open, {
  onLeft() {
    dragH.value = null;
    emit("closed");
  },
  onOpen(el) {
    measure(el);
    observer = typeof ResizeObserver === "undefined" ? null : new ResizeObserver(() => measure(el));
    observer?.observe(el);
  },
  onRelease() {
    observer?.disconnect();
    document.documentElement.classList.remove("at-sheet-behind");
  },
});
watch(behind, (v) => document.documentElement.classList.toggle("at-sheet-behind", v));

// Drag: pointer events on the grabber and the title bar (touch-action: none), touch events on the
// content so it scrolls until it is at the top and a further pull down moves the sheet instead.
let startY = 0;
let startH = 0;
let samples: { t: number; y: number }[] = [];
function begin(y: number) {
  startY = y;
  startH = panel.value?.offsetHeight ?? 0;
  samples = [{ t: performance.now(), y }];
  dragH.value = startH;
}
/** A fit sheet has one detent: the height it had when the drag began. */
const activeDetents = () => (props.fit ? { medium: startH, large: startH } : detents.value);
function move(y: number) {
  samples = [...samples.slice(-5), { t: performance.now(), y }];
  dragH.value = dragHeight(startH, y - startY, activeDetents());
}
function end() {
  if (dragH.value == null) return;
  const closeBelow = props.fit ? startH * FIT_CLOSE_SHARE : box.value.height * CLOSE_SHARE;
  const target = releaseTarget(dragH.value, velocityOf(samples), activeDetents(), closeBelow);
  dragH.value = null;
  if (target === "close") return close();
  if (props.fit || target === detent.value) return;
  haptic("selection");
  detent.value = target;
}

function onPointerDown(e: PointerEvent) {
  if (!draggable.value || e.button !== 0 || (e.target as HTMLElement).closest("button, a, input, textarea, select")) return;
  const el = e.currentTarget as HTMLElement;
  el.setPointerCapture?.(e.pointerId);
  begin(e.clientY);
  const onMove = (ev: PointerEvent) => move(ev.clientY);
  const onUp = () => {
    el.removeEventListener("pointermove", onMove);
    el.removeEventListener("pointerup", onUp);
    el.removeEventListener("pointercancel", onUp);
    end();
  };
  el.addEventListener("pointermove", onMove);
  el.addEventListener("pointerup", onUp);
  el.addEventListener("pointercancel", onUp);
}

let touchY: number | null = null;
let touchX = 0;
let touchTarget: Element | null = null;
/** Something between the finger and the sheet body is scrolled down: the pull scrolls it back first. */
function scrolled(from: Element | null): boolean {
  for (let el = from; el && el !== body.value?.parentElement; el = el.parentElement) if (el.scrollTop > 0) return true;
  return false;
}
function onTouchStart(e: TouchEvent) {
  touchY = draggable.value && e.touches.length === 1 ? e.touches[0].clientY : null;
  touchX = e.touches[0]?.clientX ?? 0;
  touchTarget = e.target as Element;
}
function onTouchMove(e: TouchEvent) {
  if (touchY == null) return;
  const y = e.touches[0].clientY;
  if (dragH.value == null) {
    const dx = Math.abs(e.touches[0].clientX - touchX);
    const dy = y - touchY;
    if ((dx > 8 && dx > Math.abs(dy)) || touchTarget?.closest(".at-swipe.is-dragging")) return void (touchY = null);
    if (dy <= 8 || dy < dx || scrolled(touchTarget)) return;
    begin(y);
  }
  e.preventDefault();
  move(y);
}
function onTouchEnd() {
  touchY = null;
  end();
}
// Vue's @touchmove is passive-agnostic; register it non-passive so preventDefault stops the scroll.
watch(body, (el, old) => {
  old?.removeEventListener("touchmove", onTouchMove);
  el?.addEventListener("touchmove", onTouchMove, { passive: false });
});

defineExpose({ close });
</script>

<template>
  <Teleport to="body">
    <div v-if="mounted" ref="layer" class="at-sheet-layer" :data-form="form" :style="{ zIndex, ...sheetBox(pane) }">
      <Transition enter-active-class="at-fade at-fade-in" leave-active-class="at-fade at-fade-out" appear>
        <div v-if="open" class="at-sheet-scrim" :class="{ 'is-light': platform === 'ios' && form === 'bottom' && detent !== 'large' }" :style="{ opacity: scrim }" @click="close" />
      </Transition>
      <Transition :enter-active-class="motion.in" :leave-active-class="motion.out" appear @after-enter="emit('opened')" @after-leave="onLeft">
        <section
          v-if="open"
          ref="panel"
          :role="role"
          aria-modal="true"
          :aria-label="ariaLabel"
          :aria-labelledby="ariaLabel || !title ? undefined : titleId"
          tabindex="-1"
          class="at-sheet"
          :class="[`at-sheet--${form}`, { 'is-dragging': dragH != null, 'is-fit': fit }, $props.class]"
          :style="panelStyle"
        >
          <div v-if="draggable" class="at-sheet-grab" aria-hidden="true" @pointerdown="onPointerDown"><i /></div>
          <header v-if="title || $slots.header || !hideClose" class="at-sheet-head" @pointerdown="onPointerDown">
            <div class="min-w-0 flex-1">
              <slot name="header">
                <h2 v-if="title" :id="titleId" class="text-[17px] font-semibold leading-6">{{ title }}</h2>
                <p v-if="description || $slots.description" class="mt-0.5 text-[13px] leading-5 text-muted-foreground"><slot name="description">{{ description }}</slot></p>
              </slot>
            </div>
            <button v-if="!hideClose" type="button" class="at-sheet-close tap-area" :aria-label="$t('关闭')" @click="close"><X class="size-4" /></button>
          </header>
          <div ref="body" class="at-sheet-body" @touchstart.passive="onTouchStart" @touchend="onTouchEnd" @touchcancel="onTouchEnd"><slot /></div>
          <footer v-if="$slots.footer" class="at-sheet-foot"><slot name="footer" /></footer>
        </section>
      </Transition>
    </div>
  </Teleport>
</template>

<style>
/* The layer is the visible viewport (keyboard aware, lib/visualViewport.ts); its padding-top is the
   status bar the large detent leaves free. Across a hinge sheetBox() narrows it to one segment. */
.at-sheet-layer {
  position: fixed;
  inset-inline: 0;
  top: var(--vv-top, 0px);
  height: var(--vv-height, 100vh);
  padding-top: var(--safe-top);
  pointer-events: none;
}
@supports (height: 100dvh) {
  .at-sheet-layer { height: var(--vv-height, 100dvh); }
}
.at-sheet-scrim { position: absolute; inset: 0; background: rgb(0 0 0 / 0.4); pointer-events: auto; transition: opacity var(--motion-fade); }
.at-sheet-scrim.is-light { background: rgb(0 0 0 / 0.16); }
.at-sheet {
  position: absolute;
  inset-inline: 0;
  bottom: 0;
  display: flex;
  flex-direction: column;
  overflow: hidden;
  outline: none;
  pointer-events: auto;
  background: hsl(var(--panel));
  color: hsl(var(--foreground));
  border-radius: 16px 16px 0 0;
  box-shadow: 0 -10px 30px rgb(0 0 0 / 0.14);
  transition: height var(--motion-sheet) var(--ease-spring);
}
.at-sheet.is-dragging { transition: none; }
[data-platform="ios"] .at-sheet { border-radius: 14px 14px 0 0; }
[data-platform="android"] .at-sheet { border-radius: 28px 28px 0 0; }
.at-sheet--wide { margin-inline: auto; width: min(640px, calc(100% - 48px)); }
.at-sheet--card { inset: 0; margin: auto; width: min(540px, calc(100% - 40px)); height: min(620px, calc(100% - 80px)); border-radius: 14px !important; box-shadow: 0 20px 60px rgb(0 0 0 / 0.25); }
.at-sheet-grab { flex: none; height: 22px; display: grid; place-items: center; touch-action: none; cursor: grab; }
.at-sheet-grab i { width: 36px; height: 5px; border-radius: 3px; background: hsl(var(--muted-foreground)); opacity: 0.4; }
[data-platform="android"] .at-sheet-grab { height: 36px; }
[data-platform="android"] .at-sheet-grab i { width: 32px; height: 4px; }
.at-sheet-head {
  flex: none;
  display: flex;
  align-items: flex-start;
  gap: 8px;
  padding: 0 max(12px, var(--safe-right)) 10px max(16px, var(--safe-left));
  touch-action: none;
}
.at-sheet--card .at-sheet-head { padding-top: 16px; touch-action: auto; }
.at-sheet-close {
  flex: none;
  display: grid;
  place-items: center;
  width: 30px;
  height: 30px;
  border-radius: 999px;
  color: hsl(var(--muted-foreground));
  background: hsl(var(--raised));
}
.at-sheet-body {
  flex: 1 1 auto;
  min-height: 0;
  overflow-x: hidden;
  overflow-y: auto;
  overscroll-behavior: contain;
  padding: 0 max(16px, var(--safe-right)) 16px max(16px, var(--safe-left));
}
.at-sheet-body:last-child { padding-bottom: calc(var(--safe-bottom) + 16px); }
/* Flush: the content draws its own padding and scrolling. */
.at-sheet-flush .at-sheet-body { display: flex; flex-direction: column; padding: 0 var(--safe-right) var(--safe-bottom) var(--safe-left); }
.at-sheet--card .at-sheet-body:last-child { padding-bottom: 20px; }
.at-sheet-foot {
  flex: none;
  display: flex;
  flex-direction: column-reverse;
  gap: 8px;
  padding: 12px max(16px, var(--safe-right)) calc(var(--safe-bottom) + 12px) max(16px, var(--safe-left));
  border-top: 1px solid hsl(var(--border));
}
.at-sheet-foot .el-button + .el-button { margin-left: 0; }
.at-sheet--card .at-sheet-foot { flex-direction: row; justify-content: flex-end; padding-bottom: 12px; }

.at-sheet-up-in { animation: at-sheet-up-in var(--motion-sheet) var(--ease-spring); }
.at-sheet-up-out { animation: at-sheet-up-out var(--motion-exit) var(--ease-exit) forwards; }
.at-sheet-pop-in { animation: at-sheet-pop-in var(--motion-settle) var(--ease-push); }
.at-sheet-pop-out { animation: at-sheet-pop-in var(--motion-exit) var(--ease-exit) reverse forwards; }
.at-fade-in { animation: at-fade-in var(--motion-fade) ease-out; }
.at-fade-out { animation: at-fade-in var(--motion-fade-out) ease-in reverse forwards; }
@keyframes at-sheet-up-in { from { transform: translateY(100%); } }
@keyframes at-sheet-up-out { to { transform: translateY(105%); } }
@keyframes at-sheet-pop-in { from { transform: translateY(6%); opacity: 0; } }

/* iOS: the page sinks behind a large sheet (card stack). */
#app { transition: transform var(--motion-sheet) var(--ease-push), border-radius var(--motion-sheet); }
html.at-sheet-behind body { background: #000; }
html.at-sheet-behind #app { transform: scale(0.92) translateY(calc(var(--safe-top) * 0.55)); border-radius: 14px; overflow: hidden; }
</style>
