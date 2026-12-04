<script setup lang="ts">
// App shell (#107 design §2, §3; the bar each window gets is navigation.navModeOf):
// - desktop (≥1024, or two side-by-side segments): the `nav` slot (project sidebar, settings list) as a fixed column;
// - medium (700–1023): a navigation rail, then that column, then the page;
// - phones: the page alone with the tab bar under it (hidden on chat pages, route meta.chat, and full-screen pages,
//   meta.full); Android's short landscape window gets the rail instead. There is no drawer: back buttons, the tabs and
//   the project list take its place.
// Back without a button (iOS edge swipe, Android back button) is wired here, on the page column.
// The safe-area insets (notch, home indicator, landscape corners) are padded here, once per column, so the
// column's own background fills behind the status bar and no page pads for them itself.
import { computed, ref } from "vue";
import { RouterView, useRoute } from "vue-router";
import { useMainScroller } from "@/lib/mainScroll";
import { cn } from "@/lib/utils";
import NavRail from "./NavRail.vue";
import { useBackGestures, useNavMode } from "./nav";
import TabBar from "./TabBar.vue";

const route = useRoute();
const mode = useNavMode();
const full = computed(() => route.meta.full === true);
const rail = computed(() => mode.value.bar === "rail" && !full.value);
const tabs = computed(() => mode.value.bar === "tabs" && !full.value && route.meta.chat !== true);
const page = ref<HTMLElement | null>(null);
const content = ref<HTMLElement | null>(null);
useMainScroller(content);
useBackGestures(page);
</script>

<template>
  <div class="relative flex h-full min-h-0 overflow-hidden max-md:bg-sidebar" :data-single="mode.list ? undefined : ''">
    <NavRail v-if="rail" />
    <div v-if="mode.list" :class="cn('h-full bg-sidebar pb-safe pt-safe', !rail && 'pl-safe')" data-shell-nav><slot name="nav" /></div>
    <div
      ref="page"
      data-main
      :class="cn('relative flex min-h-0 min-w-0 flex-1 flex-col bg-background pr-safe pt-safe', !tabs && 'pb-safe', !rail && !mode.list && 'pl-safe')"
    >
      <div ref="content" class="flex min-h-0 min-w-0 flex-1 flex-col overflow-y-auto" data-scroller><RouterView /></div>
      <TabBar v-if="tabs" />
    </div>
  </div>
</template>
