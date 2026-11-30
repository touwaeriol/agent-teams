<script setup lang="ts">
// The scrolling box of a chat column with the user-message rail along its right edge (from md
// up; phones use the outline only). It also tracks which user turns are on screen, for the rail's
// and the outline's "you are here", pausing while its page is hidden or deactivated.
import { ref, watch } from "vue";
import { useSubtreeActive } from "@/lib/active";
import { useIsMobile } from "@/lib/media";
import { cn } from "@/lib/utils";
import ChatRail from "./ChatRail.vue";
import { setVisibleTurns, turnsOnScreen } from "./state";

const props = defineProps<{ cid: string | undefined; class?: string }>();
const box = ref<HTMLElement | null>(null);
const phone = useIsMobile();
const active = useSubtreeActive();

let frame = 0;
function track() {
  if (frame || !active.value) return;
  frame = requestAnimationFrame(() => {
    frame = 0;
    if (active.value && box.value && props.cid) setVisibleTurns(props.cid, turnsOnScreen(box.value));
  });
}

watch(
  [active, box, () => props.cid] as const,
  ([on, el], _prev, onCleanup) => {
    if (!on || !el) return;
    el.addEventListener("scroll", track, { passive: true });
    let grow: ResizeObserver | undefined;
    if (typeof ResizeObserver !== "undefined") {
      grow = new ResizeObserver(track);
      grow.observe(el);
      if (el.firstElementChild) grow.observe(el.firstElementChild);
    }
    track();
    onCleanup(() => {
      el.removeEventListener("scroll", track);
      grow?.disconnect();
      cancelAnimationFrame(frame);
      frame = 0;
    });
  },
  { immediate: true, flush: "post" },
);
</script>

<template>
  <div class="relative flex min-h-0 flex-1 flex-col">
    <div ref="box" data-chat-scroll :class="cn('scroll-thin min-h-0 flex-1 overflow-y-auto', props.class)"><slot /></div>
    <ChatRail v-if="cid && !phone" :cid="cid" class="absolute bottom-3.5 right-3 top-3.5" />
  </div>
</template>
