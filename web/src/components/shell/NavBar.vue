<script setup lang="ts">
// The phone header of every page (#81 D1, #107 design §5): three parts like the Claude app — the back button on the
// left (NavButton; `left` adds buttons after it), the page's own centre (default slot: a project, a thread, a
// session title; or `title`) and its round buttons on the right. iOS centres the middle, Android aligns it left.
// Shown only in the shell's one-column layout (`single:`); wider windows keep each page's own header.
// `large` (a tab's first page): the title also shows large under the bar and collapses into it as the page scrolls
// (lib/largeTitle.ts); the bar then sticks to the top and turns frosted.
import { computed, ref } from "vue";
import { useSubtreeActive } from "@/lib/active";
import { largeTitleAt, useScrollTop } from "@/lib/largeTitle";
import { usePlatform } from "@/lib/platform";
import { useStatusTone, type StatusTone } from "@/lib/statusTone";
import { cn } from "@/lib/utils";
import NavButton from "./NavButton.vue";

defineOptions({ inheritAttrs: false });
const props = defineProps<{ title?: string; large?: boolean; scroller?: HTMLElement | null; bodyLargeTitle?: boolean }>();
const android = usePlatform().platform === "android";
const bar = ref<HTMLElement | null>(null);
const top = useScrollTop(bar, () => props.large === true, () => props.scroller);
const state = computed(() => largeTitleAt(top.value));
const collapsed = computed(() => !props.large || state.value.progress >= 1);
// With 首页 / 统筹 in the middle, the back button gives way first (NavButton drops its label), then the tabs.
const BAR = "group/bar hidden shrink-0 items-center gap-2 px-2.5 single:flex";
const TONE: Record<StatusTone, string> = {
  background: "bg-background",
  panel: "bg-panel",
  sidebar: "bg-sidebar",
  frost: "bg-panel/85 backdrop-blur-xl backdrop-saturate-150",
};
const tone = computed<StatusTone>(() => (!props.large ? "panel" : !collapsed.value ? "background" : android ? "sidebar" : "frost"));
// The status bar above takes the bar's colour (lib/statusTone.ts).
useStatusTone(bar, tone, useSubtreeActive());
</script>

<template>
  <header
    ref="bar"
    v-bind="$attrs"
    :class="
      cn(
        BAR,
        android ? 'h-16' : 'h-14',
        'sticky top-0 z-20',
        large && 'transition-colors duration-150',
        collapsed ? 'border-b border-[#EFEDE8] dark:border-border' : 'border-b border-transparent',
        TONE[tone],
      )
    "
    data-mobile-topbar
  >
    <NavButton />
    <slot name="left" />
    <div :class="cn('flex min-w-0 flex-1 group-has-[[data-project-tabs]]/bar:basis-auto', android ? 'justify-start' : 'justify-center')">
      <slot>
        <span v-if="title" class="truncate text-[17px] font-semibold" :style="large ? { opacity: state.progress } : undefined" :aria-hidden="large || undefined">{{ title }}</span>
      </slot>
    </div>
    <div class="flex shrink-0 items-center gap-1.5"><slot name="right" /></div>
  </header>
  <h1
    v-if="large && title && !bodyLargeTitle"
    :class="cn('hidden shrink-0 origin-left truncate px-4 pb-2 font-bold single:block', android ? 'text-[28px] leading-9' : 'text-[34px] leading-[41px]')"
    :style="state.scale !== 1 ? { transform: `scale(${state.scale})` } : undefined"
    data-large-title
  >
    {{ title }}
  </h1>
</template>
