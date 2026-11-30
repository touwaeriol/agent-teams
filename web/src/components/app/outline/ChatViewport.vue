<script setup lang="ts">
// The scrolling box of a chat column with the user-message rail along its right edge (from md
// up; phones use the outline only). It also tracks which user turns are on screen, for the rail's
// and the outline's "you are here".
import { onBeforeUnmount, onMounted, ref, watch } from "vue";
import { useIsMobile } from "@/lib/media";
import { cn } from "@/lib/utils";
import ChatRail from "./ChatRail.vue";
import { setVisibleTurns, turnsOnScreen } from "./state";

const props = defineProps<{ cid: string | undefined; class?: string }>();
const box = ref<HTMLElement | null>(null);
const phone = useIsMobile();

let frame = 0;
function track() {
  if (frame) return;
  frame = requestAnimationFrame(() => {
    frame = 0;
    if (box.value && props.cid) setVisibleTurns(props.cid, turnsOnScreen(box.value));
  });
}
let grow: ResizeObserver | undefined;
onMounted(() => {
  box.value?.addEventListener("scroll", track, { passive: true });
  if (typeof ResizeObserver !== "undefined" && box.value?.firstElementChild) {
    grow = new ResizeObserver(track);
    grow.observe(box.value.firstElementChild);
  }
  track();
});
watch(() => props.cid, track);
onBeforeUnmount(() => {
  box.value?.removeEventListener("scroll", track);
  grow?.disconnect();
  cancelAnimationFrame(frame);
});
</script>

<template>
  <div class="relative flex min-h-0 flex-1 flex-col">
    <div ref="box" :class="cn('scroll-thin min-h-0 flex-1 overflow-y-auto', props.class)"><slot /></div>
    <ChatRail v-if="cid && !phone" :cid="cid" class="absolute bottom-3.5 right-3 top-3.5" />
  </div>
</template>
