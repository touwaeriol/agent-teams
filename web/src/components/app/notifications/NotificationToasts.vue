<script setup lang="ts">
// The in-app notification cards (lib/inAppToasts.ts). Wider windows: a 360px column in the top right corner, under the
// pages' 56px header (clear of the header's buttons and of ChatFab at the bottom right). Phones: a card sliding down
// under the status bar, inset from both edges, swiped up to close. Fixed, so it takes no room from the layout.
// Pointing at a card (or touching it) pauses every timer; a click opens its page.
import { X } from "lucide-vue-next";
import { ref } from "vue";
import { $t } from "@/i18n";
import { SWIPE_CLOSE, type Toast, type ToastStack } from "@/lib/inAppToasts";

const props = defineProps<{ stack: ToastStack }>();
const emit = defineEmits<{ open: [url: string] }>();

const open = (t: Toast) => {
  const url = props.stack.open(t.tag);
  if (url) emit("open", url);
};

// Swipe up (phones): the card follows the finger upwards and goes past SWIPE_CLOSE.
const drag = ref<{ tag: string; y0: number; dy: number } | null>(null);
const touchStart = (t: Toast, e: TouchEvent) => {
  drag.value = { tag: t.tag, y0: e.touches[0]?.clientY ?? 0, dy: 0 };
  props.stack.pause();
};
const touchMove = (e: TouchEvent) => {
  if (drag.value) drag.value.dy = Math.min(0, (e.touches[0]?.clientY ?? 0) - drag.value.y0);
};
const touchEnd = () => {
  const d = drag.value;
  drag.value = null;
  if (d && d.dy < -SWIPE_CLOSE) props.stack.close(d.tag);
  props.stack.resume();
};
const offset = (t: Toast) => (drag.value?.tag === t.tag ? { transform: `translateY(${drag.value.dy}px)`, transition: "none" } : undefined);
</script>

<template>
  <div
    class="pointer-events-none fixed inset-x-0 top-[calc(var(--safe-top)+0.5rem)] z-[3000] flex flex-col items-center gap-2 px-3 md:left-auto md:right-4 md:top-[calc(var(--safe-top)+4rem)] md:w-[360px] md:px-0"
    data-toasts
  >
    <TransitionGroup name="at-toast">
      <div
        v-for="t in stack.shown.value"
        :key="t.tag"
        role="status"
        class="at-toast pointer-events-auto relative w-full max-w-[420px] cursor-pointer select-none rounded-xl border border-border bg-popover py-2.5 pl-3.5 pr-9 text-popover-foreground shadow-lg"
        :style="offset(t)"
        :data-toast="t.tag"
        @click="open(t)"
        @mouseenter="stack.pause"
        @mouseleave="stack.resume"
        @touchstart.passive="touchStart(t, $event)"
        @touchmove.passive="touchMove"
        @touchend="touchEnd"
        @touchcancel="touchEnd"
      >
        <div class="flex min-w-0 items-center gap-1.5 text-[13px] font-medium leading-5">
          <span :class="['size-1.5 shrink-0 rounded-full', t.tone === 'bad' ? 'bg-bad' : 'bg-info']" />
          <span class="truncate">{{ t.title }}</span>
          <span v-if="t.count > 1" class="shrink-0 rounded-full bg-raised px-1.5 text-[11px] leading-4 text-muted-foreground" data-toast-count>{{ t.count }}</span>
        </div>
        <p v-if="t.body" class="at-wrap m-0 mt-0.5 line-clamp-2 text-[13px] leading-5 text-muted-foreground" :title="t.body">{{ t.body }}</p>
        <button
          type="button"
          class="tap-area absolute right-2 top-2 grid size-6 place-items-center rounded-md text-muted-foreground hover:bg-raised hover:text-foreground"
          :aria-label="$t('关闭')"
          data-toast-close
          @click.stop="stack.close(t.tag)"
        >
          <X class="size-3.5" />
        </button>
      </div>
    </TransitionGroup>
    <div v-if="stack.hidden.value" class="pointer-events-auto rounded-full border border-border bg-popover px-3 py-1 text-xs text-muted-foreground shadow-sm" data-toast-more>
      {{ $t("还有 {n} 条", { n: stack.hidden.value }) }}
    </div>
  </div>
</template>

<style scoped>
.at-toast { transition: transform var(--motion-push) var(--ease-push), opacity var(--motion-push); }
.at-toast-enter-from { opacity: 0; transform: translateY(-12px); }
@media (min-width: 700px) { .at-toast-enter-from { transform: translateX(24px); } }
.at-toast-leave-to { opacity: 0; }
html[data-motion="reduce"] .at-toast { transition: opacity var(--motion-push); transform: none; }
</style>
