<script setup lang="ts">
// The scrolling box of a chat column with the user-message rail along its right edge (from md
// up; phones use the outline only) and the floating 待处理 / 回到底部 buttons at its bottom right
// (ChatFab; while cards wait, the chat's end keeps the buttons' height clear, also for scrolling to
// the end). It also tracks which user turns are on screen, for the rail's and the outline's "you
// are here", pausing while its page is hidden or deactivated. `lead` / `speaker` name the askers.
// A tap or a drag down on it puts the on-screen keyboard away (installKeyboardDismiss).
import { computed, ref, watch } from "vue";
import { useQuestions } from "@/api/queries";
import type { FabCard } from "@/components/app/cards/waiting";
import { useSubtreeActive } from "@/lib/active";
import { useSingleColumn } from "@/components/shell/nav";
import { pendingCards } from "@/lib/pending";
import { cn } from "@/lib/utils";
import { installKeyboardDismiss } from "@/lib/visualViewport";
import ChatFab from "./ChatFab.vue";
import ChatRail from "./ChatRail.vue";
import { setVisibleTurns, turnsOnScreen } from "./state";

const props = defineProps<{
  cid: string | undefined;
  class?: string;
  lead?: string;
  speaker?: string;
  /** Cards drawn after the chat or beside it that share the floating hand button's count with 等你处理. */
  more?: FabCard[];
}>();
const box = ref<HTMLElement | null>(null);
const phone = useSingleColumn();
const active = useSubtreeActive();
const questions = useQuestions(() => props.cid);
const cards = computed(() => [...pendingCards(questions.data.value), ...(props.more ?? []).map((m) => m.card)]);
const names = computed(() => Object.fromEntries((props.more ?? []).map((m) => [m.card.id, m.label])));
const links = computed(() => Object.fromEntries((props.more ?? []).filter((m) => m.to).map((m) => [m.card.id, m.to!])));
/** Room the buttons take at the chat's end while cards wait (two buttons and the gap between; --fab-space in index.css). */
const fabSpace = computed(() => (!cards.value.length ? undefined : phone.value ? "var(--fab-space)" : "90px"));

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
    const stopDismiss = installKeyboardDismiss(el);
    onCleanup(() => {
      stopDismiss();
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
  <!-- The floating buttons never leave the chat area (overflow-clip) and step aside when it is too short for them (.at-fab-host). -->
  <div class="at-fab-host relative flex min-h-0 flex-1 flex-col overflow-clip">
    <div ref="box" data-chat-scroll :class="cn('scroll-thin min-h-0 flex-1 overflow-y-auto overflow-x-hidden overscroll-y-contain', props.class)" :style="fabSpace ? { scrollPaddingBottom: fabSpace } : undefined">
      <slot />
      <div v-if="fabSpace" :style="{ height: fabSpace }" aria-hidden="true" data-fab-space />
    </div>
    <ChatRail v-if="cid && !phone" :cid="cid" class="absolute bottom-3.5 right-3 top-3.5" />
    <ChatFab v-if="cid" :cid="cid" :box="box" :cards="cards" :lead="lead" :speaker="speaker" :names="names" :links="links" />
  </div>
</template>
