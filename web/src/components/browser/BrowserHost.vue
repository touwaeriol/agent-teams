<script setup lang="ts">
// Holds the browser picture over whatever page is open, and brings it up when an employee needs the user's help
// (lib/browser/requests.ts). It lies over the app's dialogs too, which would otherwise hide what the user is asked for; its
// own menus and dialogs lie over it (FLOAT_Z, .at-float). A link to a picture (?browser=) opens the window on wide screens
// and leaves the address.
import { computed, onMounted, ref, watch } from "vue";
import { useRoute, useRouter } from "vue-router";
import { useMe } from "@/api/queries";
import { useProjectEvents } from "@/api/sse";
import { useSingleColumn } from "@/components/shell/nav";
import { goBackIf } from "@/lib/back";
import { addressOf, CLOSED, closed, leftOpen, opened, raised, readAddress, settled, type Shown } from "@/lib/browser/requests";
import { service } from "@/lib/browser/service";
import { inAppToasts } from "@/lib/inAppToasts";
import { useIsWide } from "@/lib/media";
import { useProjectUiStore } from "@/stores/projectUi";
import BrowserScreen from "./BrowserScreen.vue";
import FloatWindow from "./FloatWindow.vue";
import HelpPrompt from "./HelpPrompt.vue";
import { looked, useWaitingHelp, viewer } from "./viewer";

/** The layer of .at-float (styles/element.css). */
const FLOAT_Z = 4000;

const route = useRoute();
const router = useRouter();
const wide = useIsWide();
const phone = useSingleColumn();
const store = useProjectUiStore();
const me = useMe();
const { requests, waiting, dismissed, dismiss } = useWaitingHelp();
const pagePid = computed(() => (typeof route.params.pid === "string" ? route.params.pid : ""));

// The picture that takes the screen, by the page's address.
const screen = computed(() => (wide.value ? null : readAddress(route.query.browser)));

// Another project's picture goes on while the user is elsewhere: its events too.
const shownPid = computed(() => screen.value?.pid ?? (wide.value && viewer.value.on ? viewer.value.pid : undefined));
useProjectEvents(() => (shownPid.value === pagePid.value ? undefined : shownPid.value));

// How the user left the window comes back after a reload.
onMounted(() => {
  const was = pagePid.value ? store.of(me.data.value?.id, pagePid.value).browserOpen : undefined;
  if (wide.value && was && !viewer.value.on) viewer.value = opened(viewer.value, { cid: was.cid, pid: pagePid.value, key: was.key }, was.shape);
});
watch(viewer, (now, before = CLOSED) => {
  const [a, b] = [leftOpen(before), leftOpen(now)];
  if (JSON.stringify(a) === JSON.stringify(b)) return;
  if (a && a.pid !== b?.pid) store.update(me.data.value?.id, a.pid, { browserOpen: null });
  if (b) store.update(me.data.value?.id, b.pid, { browserOpen: b.open });
}, { immediate: true });

const withScreen = (at: Shown) => ({ path: route.path, query: { ...route.query, browser: addressOf(at) } });
const withoutScreen = () => {
  const { browser: _browser, ...query } = route.query;
  return { path: route.path, query };
};
const select = (key: string) => screen.value && void router.replace(withScreen({ ...screen.value, key }));
const leave = () => {
  const { path } = route;
  goBackIf(router, withoutScreen(), (back) => back.path === path && !back.query.browser);
};
watch(
  [() => readAddress(route.query.browser), wide] as const,
  ([at, on]) => {
    if (!on || !at) return;
    viewer.value = opened(viewer.value, at);
    void router.replace(withoutScreen());
  },
  { immediate: true },
);
// The window got narrow while the picture is open: it takes the screen. One a request brought up is asked for again as a card.
watch(wide, (on) => {
  const v = viewer.value;
  if (on || !v.on) return;
  viewer.value = closed(v);
  if (!v.ask && v.shape !== "icon") void router.push(withScreen(v));
});

/** The request the card of a narrow window led to: once it is done the picture leaves the screen. */
const screenAsk = ref("");
const answered = (id: string | undefined) => Boolean(id) && !requests.value.some((r) => r.id === id);
watch(
  () => answered(viewer.value.ask?.id),
  (done) => done && (viewer.value = settled(viewer.value)),
);
watch(
  () => answered(screenAsk.value),
  (done) => {
    if (!done) return;
    screenAsk.value = "";
    if (screen.value) leave();
  },
);
watch(
  () => [waiting.value[0]?.id, wide.value, viewer.value.on, viewer.value.shape],
  () => wide.value && (viewer.value = raised(viewer.value, waiting.value[0])),
  { immediate: true },
);
// Put away in another window of the app: here too, unless the user is at it.
watch(
  () => viewer.value.ask && viewer.value.shape === "small" && dismissed(viewer.value.ask.id, viewer.value.pid),
  (gone) => gone && (viewer.value = settled(viewer.value)),
);
// Left the screen with its request open: like closing the window.
watch(screen, (now, before) => {
  if (now || !before || wide.value) return;
  screenAsk.value = "";
  if (requests.value.some((r) => r.cid === before.cid && r.tab === before.key)) dismiss();
});
function goHelp() {
  const r = waiting.value[0];
  if (!r) return;
  looked.add(r.id);
  screenAsk.value = r.id;
  void router.push(withScreen({ ...r, key: r.tab }));
}
// The notification card of the same question would only say it twice.
watch(
  () => inAppToasts.shown.value.filter((t) => requests.value.some((r) => t.url.includes(`card=${r.id}`))),
  (same) => same.forEach((t) => inAppToasts.close(t.tag)),
);
</script>

<template>
  <el-config-provider :z-index="FLOAT_Z">
    <Teleport v-if="service.up.value" to="body">
      <FloatWindow v-if="wide && viewer.on" :key="viewer.turn" />
      <BrowserScreen v-else-if="screen" :cid="screen.cid" :at="screen.key" :phone="phone" @select="select" @close="leave" />
      <HelpPrompt v-else-if="!wide && waiting[0]" :key="waiting[0].id" :request="waiting[0]" @go="goHelp" @close="dismiss" />
    </Teleport>
  </el-config-provider>
</template>
