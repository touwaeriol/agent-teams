<script setup lang="ts">
// Pull to refresh (#107 design §4) for a phone list: put it around the list; `refresh` returns a promise that settles
// when the data is fresh. Pulled at the top of the shell's scroller ([data-scroller], else this element), the
// indicator follows the finger; from 60 px it is armed (a haptic tick) and a release refreshes. iOS: a spinner in a gap
// that opens above the list; Android: the Material circle that drops in over it. Reduced motion: no turning while
// pulled, the indicator just appears once armed. Touch only (a mouse has the page's own reload). Maths: lib/pullRefresh.ts.
//
//   <PullToRefresh :refresh="() => qc.refetchQueries({ queryKey: keys.projects })"> <GroupedList …/> </PullToRefresh>
import { haptic } from "@/lib/haptics";
import { useReducedMotion } from "@/lib/motion";
import { usePlatform } from "@/lib/platform";
import { PULL_HOLD, pullArmed, pullDistance, pulling } from "@/lib/pullRefresh";
import { $t } from "@/i18n";
import { computed, onBeforeUnmount, onMounted, ref } from "vue";

const props = withDefaults(defineProps<{ refresh: () => Promise<unknown>; disabled?: boolean }>(), { disabled: false });
const android = usePlatform().platform === "android";
const reduced = useReducedMotion();
const root = ref<HTMLElement | null>(null);
const pull = ref(0);
const busy = ref(false);
const armed = computed(() => pullArmed(pull.value));
/** iOS: the gap above the list; Android: how far the circle has dropped. */
const shown = computed(() => (busy.value ? PULL_HOLD : pull.value));
const spin = computed(() => (reduced.value ? 0 : pull.value * 6));

let scroller: HTMLElement | null = null;
let y0: number | null = null;
let x0 = 0;

function onStart(e: TouchEvent) {
  y0 = !props.disabled && !busy.value && e.touches.length === 1 && (scroller?.scrollTop ?? 0) <= 0 ? e.touches[0].clientY : null;
  x0 = e.touches[0]?.clientX ?? 0;
}
function onMove(e: TouchEvent) {
  if (y0 == null) return;
  // Disabled mid-pull (a long press turned into a row drag): let go without refreshing.
  if (props.disabled) return void ((y0 = null), (pull.value = 0));
  const dy = e.touches[0].clientY - y0;
  const dx = Math.abs((e.touches[0]?.clientX ?? x0) - x0);
  if (pull.value === 0 && ((dx > 8 && dx > Math.abs(dy)) || (e.target as Element | null)?.closest?.(".at-swipe.is-dragging"))) return void (y0 = null);
  if (!pulling(dy, pull.value)) return;
  if (e.cancelable) e.preventDefault();
  const was = armed.value;
  pull.value = pullDistance(dy);
  if (armed.value && !was) haptic("medium");
}
async function onEnd() {
  if (y0 == null) return;
  y0 = null;
  const go = armed.value;
  pull.value = 0;
  if (!go) return;
  busy.value = true;
  try {
    await Promise.all([props.refresh(), new Promise((r) => setTimeout(r, 400))]);
  } finally {
    busy.value = false;
  }
}

onMounted(() => {
  const el = root.value!;
  scroller = el.closest<HTMLElement>("[data-page-scroller], [data-scroller]") ?? el;
  el.addEventListener("touchstart", onStart, { passive: true });
  el.addEventListener("touchmove", onMove, { passive: false });
  el.addEventListener("touchend", onEnd);
  el.addEventListener("touchcancel", onEnd);
});
onBeforeUnmount(() => {
  const el = root.value;
  el?.removeEventListener("touchstart", onStart);
  el?.removeEventListener("touchmove", onMove);
  el?.removeEventListener("touchend", onEnd);
  el?.removeEventListener("touchcancel", onEnd);
});
</script>

<template>
  <div ref="root" class="at-ptr" :class="{ 'is-pulling': pull > 0, 'is-armed': armed || busy, 'is-busy': busy, 'is-reduced': reduced }">
    <div class="at-ptr-ind" :style="android ? { transform: `translateY(${Math.min(80, shown) - 48}px)` } : { height: `${shown}px` }" role="status" :aria-label="busy ? $t('正在刷新') : undefined">
      <span class="at-ptr-spin" :style="spin && !busy ? { transform: `rotate(${spin}deg)` } : undefined" />
    </div>
    <slot />
  </div>
</template>

<style>
.at-ptr { position: relative; }
.at-ptr-ind { display: flex; height: 0; align-items: flex-end; justify-content: center; overflow: hidden; transition: height var(--motion-settle) var(--ease-push); }
.at-ptr.is-pulling .at-ptr-ind { transition: none; }
.at-ptr-spin { width: 22px; height: 22px; margin-bottom: 14px; border-radius: 50%; border: 2.5px solid hsl(var(--border)); border-top-color: hsl(var(--foreground)); opacity: 0.3; }
.at-ptr.is-armed .at-ptr-spin { opacity: 1; }
.at-ptr.is-busy .at-ptr-spin { animation: at-spin 0.7s linear infinite; }
.at-ptr.is-reduced:not(.is-armed) .at-ptr-spin { opacity: 0; }
[data-platform="android"] .at-ptr-ind {
  position: absolute; z-index: 15; top: 0; left: 50%; width: 40px; height: 40px; margin-left: -20px; align-items: center;
  border-radius: 20px; background: hsl(var(--panel)); box-shadow: 0 2px 6px rgb(0 0 0 / 0.2); transform: translateY(-48px);
  transition: transform var(--motion-settle) var(--ease-push), opacity var(--motion-fade);
}
/* At rest the circle hides above the list (it would show over the header otherwise). */
[data-platform="android"] .at-ptr:not(.is-pulling, .is-busy) .at-ptr-ind { opacity: 0; }
[data-platform="android"] .at-ptr.is-reduced:not(.is-armed) .at-ptr-ind { visibility: hidden; }
[data-platform="android"] .at-ptr-spin { margin: 0; border-color: transparent; border-top-color: hsl(var(--brand)); border-right-color: hsl(var(--brand)); opacity: 1; }
</style>
