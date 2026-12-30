<script setup lang="ts">
// App shell (#107 design §2, §3; the bar each window gets is navigation.navModeOf):
// - desktop (≥1024): the `nav` slot (project sidebar, settings list) as a fixed column;
// - medium (700–1023): a navigation rail, then that column, then the page;
// - across a hinge (two viewport segments): the column in one segment with the tab bar under it, the page in the other
//   (side by side: column left; stacked, table-top: page on top), nothing in the hinge (layout.foldBoxes);
// - phones: the page alone with the tab bar under it (hidden on chat pages, route meta.chat, and full-screen pages,
//   meta.full); Android's short landscape window gets the rail instead. There is no drawer: back buttons, the tabs and
//   the project list take its place.
// The page column is the `page` size container (container-type: inline-size, for the page-sm: variant). That applies size
// and style containment only, not layout or paint, so it is not a containing block: position: fixed overlays inside the
// page (the library panel, Element poppers) stay relative to the viewport (checked in Chromium and WebKit screenshots).
// Back without a button (iOS edge swipe, Android back button) is wired here, on the page column.
// The page's scroller is opaque (bg-background): a push / pop captures it as the view transition's page (at-page,
// lib/transitions.ts), and a transparent snapshot would let the page underneath show through the one sliding over it.
// System notifications (NotificationRuntime) live here too: every signed-in shell has this frame.
// The safe-area insets (notch, home indicator, landscape corners) are padded here, once per column, so the
// column's own background fills behind the status bar and no page pads for them itself.
import { computed, ref } from "vue";
import { RouterView, useRoute } from "vue-router";
import NotificationRuntime from "@/components/app/notifications/NotificationRuntime.vue";
import BrowserHost from "@/components/browser/BrowserHost.vue";
import { foldBoxes, usePane } from "@/lib/layout";
import { useMainScroller } from "@/lib/mainScroll";
import { cn } from "@/lib/utils";
import NavRail from "./NavRail.vue";
import { useBackGestures, useNavMode } from "./nav";
import TabBar from "./TabBar.vue";

const route = useRoute();
const mode = useNavMode();
const full = computed(() => route.meta.full === true);
const locked = computed(() => full.value || route.meta.chat === true);
const rail = computed(() => mode.value.bar === "rail" && !full.value);
const list = computed(() => mode.value.list && !full.value);
/** The tab bar under the list column (across a hinge), else under the page (phones, not on chat pages). Above it the
 * column scrolls: a table-top half with large text is shorter than the sidebar's fixed parts, which would run under it. */
const listTabs = computed(() => mode.value.bar === "tabs" && list.value);
const tabs = computed(() => mode.value.bar === "tabs" && !mode.value.list && !full.value && route.meta.chat !== true);
const pane = usePane();
const fold = computed(() => (list.value ? foldBoxes(pane.value) : null));
/** Table-top: the page is the top segment and the list the bottom one, so each pads only its own screen edge. */
const stacked = computed(() => fold.value !== null && pane.value.fold === "stacked");
const page = ref<HTMLElement | null>(null);
const content = ref<HTMLElement | null>(null);
useMainScroller(content);
useBackGestures(page);
</script>

<template>
  <div class="relative flex h-full min-h-0 overflow-hidden max-md:bg-sidebar" :style="fold?.frame" :data-single="mode.list ? undefined : ''">
    <NavRail v-if="rail" />
    <div v-if="list" :class="cn('flex h-full flex-col bg-sidebar pb-safe', !stacked && 'pt-safe', !rail && 'pl-safe', fold && 'shrink-0 [&>*>*]:!w-full')" :style="fold?.list" data-shell-nav>
      <div :class="cn('flex min-h-0 flex-1', listTabs && 'overflow-y-auto overflow-x-hidden overscroll-y-contain')"><slot name="nav" /></div>
      <TabBar v-if="listTabs" />
    </div>
    <div
      ref="page"
      data-main
      :class="cn('relative flex [container:page/inline-size] min-h-0 min-w-0 flex-1 flex-col overflow-hidden bg-background pr-safe pt-safe', !tabs && !stacked && 'pb-safe', !rail && !list && 'pl-safe')"
      :style="fold?.page"
    >
      <div
        ref="content"
        :class="cn('flex min-h-0 min-w-0 flex-1 flex-col bg-background', locked ? 'overflow-hidden' : 'overflow-y-auto overflow-x-hidden overscroll-none')"
        data-scroller
      >
        <RouterView />
      </div>
      <TabBar v-if="tabs" />
    </div>
    <NotificationRuntime />
    <BrowserHost />
  </div>
</template>
