<script setup lang="ts">
// App shell: a fixed sidebar on desktop; on phones a push drawer (the content slides right by the drawer's width, keeps a rounded peek strip that
// closes it, and is only transformed, never remounted, so scroll positions survive). The `nav` slot gets
// `{ close }` (undefined for the desktop copy); drawer items call it on navigate, and a path change closes it too (query-only changes do not).
// Pages open the drawer with useShell().openNav.
// The safe-area insets (notch, home indicator, landscape corners) are padded here, once per column, so the
// column's own background fills behind the status bar and no page pads for them itself.
import { ref, watch } from "vue";
import { $t } from "@/i18n";
import { RouterView, useRoute } from "vue-router";
import { useMainScroller } from "@/lib/mainScroll";
import { cn } from "@/lib/utils";
import { provideShell } from "./shell";

const open = ref(false);
const route = useRoute();
watch(() => route.path, () => (open.value = false));
provideShell({ openNav: () => (open.value = true) });
const close = () => (open.value = false);
const content = ref<HTMLElement | null>(null);
useMainScroller(content);

const EASE = "duration-300 [transition-timing-function:cubic-bezier(0.22,1,0.36,1)]";
</script>

<template>
  <div class="relative flex h-full min-h-0 overflow-hidden max-md:bg-sidebar">
    <div class="hidden h-full bg-sidebar pb-safe pl-safe pt-safe md:block" data-shell-nav><slot name="nav" :close="undefined" /></div>
    <div
      data-drawer
      :aria-hidden="!open"
      :inert="!open || undefined"
      :class="cn('absolute inset-y-0 left-0 w-[min(312px,82vw)] pb-safe pl-safe pt-safe transition-[transform,opacity] md:hidden [&>*]:w-full [&>*]:border-r-0', EASE, open ? 'translate-x-0 opacity-100' : '-translate-x-6 opacity-40')"
    >
      <slot name="nav" :close="close" />
    </div>
    <div
      data-main
      :class="cn('relative flex min-h-0 min-w-0 flex-1 flex-col bg-background pb-safe pr-safe pt-safe max-md:pl-safe transition-[transform,border-radius,box-shadow]', EASE, open && 'max-md:translate-x-[min(312px,82vw)] max-md:overflow-clip max-md:rounded-l-[24px] max-md:shadow-2xl')"
    >
      <div ref="content" class="flex min-h-0 min-w-0 flex-1 flex-col overflow-y-auto"><RouterView /></div>
      <button v-if="open" type="button" data-peek :aria-label="$t('收起侧栏')" class="absolute inset-0 z-40 h-full w-full cursor-pointer md:hidden" @click="close" />
    </div>
  </div>
</template>
