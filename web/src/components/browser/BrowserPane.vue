<script setup lang="ts">
// A task's or session's browser: which one (BrowserSwitch), its tabs, the address and the live picture, which takes clicks
// and keys at any time while the employees go on. The same view in every place; the place puts its own buttons into the
// `controls` slot and may drag the window by the header ([data-view-bar]).
// On phones a bar above the keyboard types into the page and the tools sit at the bottom.
import { useQueryClient } from "@tanstack/vue-query";
import { ArrowLeft, Globe, Keyboard, Maximize2, Plus, RotateCw, X, ZoomIn, ZoomOut } from "lucide-vue-next";
import { computed, nextTick, onBeforeUnmount, ref, watch } from "vue";
import { keys, useBrowsers } from "@/api/queries";
import type { BrowserSetup, BrowserTab, BrowserView } from "@/api/views";
import EmptyState from "@/components/common/EmptyState.vue";
import Loading from "@/components/common/Loading.vue";
import { ROUND_BUTTON } from "@/components/shell/shell";
import { $t } from "@/i18n";
import { browsersIn, isBlank, lookOf, resolve, sizeOf, tabsIn, tabUser, type StagePhase } from "@/lib/browser/browsers";
import type { ViewInput } from "@/lib/browser/wire";
import { isTouchPlatform } from "@/lib/platform";
import AddressBar from "./AddressBar.vue";
import BrowserState from "./BrowserState.vue";
import BrowserSwitch from "./BrowserSwitch.vue";
import HelpBar from "./HelpBar.vue";
import LiveStage from "./LiveStage.vue";
import StageNote from "./StageNote.vue";
import TabStrip from "./TabStrip.vue";
import TypeBar from "./TypeBar.vue";
import { useBox } from "./useBox";
import { useBrowserActions } from "./useBrowserActions";
import { useLiveView } from "./useLiveView";
import { useHelpRequests } from "./viewer";

const props = defineProps<{ cid: string; at: string; phone?: boolean; /** A small window: no address bar, and the picture may be too small to hit. */ small?: boolean }>();
const emit = defineEmits<{ select: [key: string]; close: []; done: []; enlarge: [] }>();

const qc = useQueryClient();
const { data, isLoading } = useBrowsers(() => props.cid);
const all = computed(() => browsersIn(data.value));
const shown = computed(() => resolve(data.value, props.at));
const browser = computed(() => shown.value.browser);
const live = computed(() => browser.value?.phase === "live");
const view = useLiveView(
  () => (live.value && shown.value.tab ? { browser: browser.value!.id, tab: shown.value.tab.id } : null),
  () => void qc.invalidateQueries({ queryKey: keys.browsers(props.cid) }),
);
/** The tab on screen as the view tells it: ahead of the list. */
const tab = computed<BrowserTab | undefined>(() => {
  const { tab: t } = shown.value;
  const now = view.page.value;
  return t && now ? { ...t, url: now.url, title: now.title } : t;
});
const list = computed(() => tabsIn(browser.value).map((t) => (t.id === tab.value?.id ? tab.value : t)));
const phase = computed<StagePhase | undefined>(() => (live.value && (view.link.value === "lost" || view.link.value === "ended") ? "reconnecting" : browser.value?.phase));
const located = computed(() => (browser.value && tab.value ? { browser: browser.value, tab: tab.value } : undefined));

const root = ref<HTMLElement | null>(null);
const rootBox = useBox(root);
const roomy = computed(() => rootBox.value.w >= 520);

/** An employee waits for the user in this tab (or did, before its browser was closed for want of use). */
const requests = useHelpRequests();
const request = computed(() => requests.value.find((r) => r.cid === props.cid && (tab.value ? r.tab === tab.value.id : r.browser === browser.value?.id)));

const actions = useBrowserActions(() => props.cid);
/** A browser the user opened with nothing in it gets a tab as soon as it runs, and a new tab the cursor in its address. */
const made = ref({ browser: "", tab: "" });
const create = (kind: "task" | "incognito", setup?: BrowserSetup) =>
  actions.create.mutate({ kind, setup }, {
    onSuccess: (b) => {
      made.value.browser = b.id;
      emit("select", b.id);
    },
  });
const add = (id: string) =>
  actions.addTab.mutate(id, {
    onSuccess: (t) => {
      made.value.tab = t.id;
      emit("select", t.id);
    },
  });
watch(
  () => live.value && browser.value?.id === made.value.browser && made.value.browser,
  (id) => {
    if (!id) return;
    made.value.browser = "";
    if (!list.value.length) add(id);
  },
);
function remove(b: BrowserView) {
  if (b.id === browser.value?.id) emit("select", all.value.find((x) => x.id !== b.id)?.id ?? "");
  actions.close.mutate(b);
}
function closeTab(id: string) {
  if (id === tab.value?.id) emit("select", browser.value!.id);
  actions.closeTab.mutate({ browser: browser.value!.id, tab: id });
}
function reopen() {
  const b = browser.value;
  if (!b) return;
  if (!list.value.length) made.value.browser = b.id;
  actions.open.mutate(b.id);
}

const blank = computed(() => live.value && Boolean(tab.value) && !tab.value!.who && isBlank(tab.value!.url));
const address = ref<InstanceType<typeof AddressBar> | null>(null);
watch(
  () => blank.value && tab.value?.id === made.value.tab,
  async (on) => {
    if (!on || props.phone) return;
    await nextTick();
    address.value?.focus();
  },
);

// The picture as large as it fits; on phones twice that while enlarged, moved with a finger.
const stage = ref<HTMLElement | null>(null);
const box = useBox(stage);
const zoomed = ref(false);
const ratio = computed(() => {
  const f = view.frame.value;
  const s = sizeOf(browser.value);
  return f ? f.width / f.height : s.w / s.h;
});
const pageWidth = computed(() => view.frame.value?.deviceWidth ?? sizeOf(browser.value).w);
const pad = computed(() => (props.phone || props.small ? 0 : 24));
const fit = computed(() => Math.max(0, Math.floor(Math.min(pageWidth.value * 1.25, box.value.w - pad.value, (box.value.h - pad.value) * ratio.value))));
const width = computed(() => (zoomed.value ? box.value.w * 2.1 : fit.value));
watch(() => tab.value?.id, () => (zoomed.value = false));
watch(zoomed, async (on) => {
  await nextTick();
  const el = stage.value;
  if (on && el) el.scrollTo((el.scrollWidth - el.clientWidth) / 2, (el.scrollHeight - el.clientHeight) / 2);
});

/** A click into a picture shown at less than 60%: it works, and offers the large one for a moment. */
const tight = computed(() => props.small && live.value && Boolean(tab.value) && !blank.value && fit.value / pageWidth.value < 0.6);
const nudge = ref(false);
let timer: ReturnType<typeof setTimeout> | undefined;
function onStage() {
  if (!tight.value) return;
  nudge.value = true;
  clearTimeout(timer);
  timer = setTimeout(() => (nudge.value = false), 4000);
}
watch(tight, (on) => on || (nudge.value = false));
onBeforeUnmount(() => clearTimeout(timer));

const touch = computed(() => props.phone || isTouchPlatform());
const typing = ref(false);
const bar = ref<InstanceType<typeof TypeBar> | null>(null);
watch(() => live.value && tab.value?.id, () => (typing.value = false));
/** The keyboard goes from the page back to the window's own buttons. */
const leaveStage = () => root.value?.querySelector<HTMLElement>("[data-browser-switch]")?.focus();
const send = (list: ViewInput[]) => list.forEach(view.send);

const PRIMARY = "inline-flex h-8 shrink-0 items-center justify-center gap-1.5 whitespace-nowrap rounded-lg bg-primary px-3 text-[13px] font-medium text-primary-foreground hover:opacity-90 disabled:opacity-60";
const TOOL = "flex size-11 shrink-0 items-center justify-center rounded-lg text-foreground/80 active:bg-raised disabled:opacity-35 [&_svg]:size-5";
</script>

<template>
  <section ref="root" class="flex h-full min-h-0 min-w-0 flex-col bg-panel" :aria-label="$t('浏览器')" data-browser-view>
    <header :class="['flex shrink-0 items-center gap-1 py-1.5', small ? 'min-h-12 px-1.5' : 'min-h-14 px-2.5', !phone && !small && 'border-b']" data-view-bar>
      <button v-if="phone" type="button" :aria-label="$t('收起画面')" :class="ROUND_BUTTON" data-browser-close @click="emit('close')"><X class="size-5" :stroke-width="1.8" /></button>
      <BrowserSwitch :list="all" :browser="browser" :bare="Boolean(request) && roomy" @select="(k) => emit('select', k)" @create="create" @remove="remove" />
      <HelpBar v-if="request && roomy" :request="request" :at="located" class="mr-1 pl-0.5" @done="emit('done')" />
      <div v-else class="flex min-w-0 flex-1 items-center gap-2 text-xs text-muted-foreground" data-browser-who>
        <template v-if="located && located.tab.who && !request && (roomy || phone)">
          <BrowserState :look="lookOf(located.browser, located.tab)" />
          <span v-if="live && !phone" class="truncate" data-browser-doing>{{ tabUser(located.browser, located.tab) }} {{ located.tab.doing }}</span>
        </template>
      </div>
      <slot name="controls" />
    </header>
    <HelpBar v-if="request && !roomy" :request="request" :at="located" :phone="phone" :class="['!flex-none pl-3', phone ? 'pb-2.5 pr-2.5' : 'pb-2 pr-2']" @done="emit('done')" />

    <TabStrip v-if="browser && list.length" :browser="browser" :list="list" :current="tab?.id" class="shrink-0" @select="(id) => emit('select', id)" @add="add(browser.id)" @close="closeTab" />
    <AddressBar v-if="tab && phase !== 'failed' && (!small || blank)" ref="address" :key="tab.id" :url="tab.url" :page="view.page.value" :readonly="view.link.value !== 'live'" :bare="phone" @send="view.send" />

    <div class="relative flex min-h-0 flex-1 bg-raised/60">
      <Loading v-if="!data && isLoading" class="flex-1" />
      <div v-else-if="!tab && (!browser || live)" class="flex flex-1 items-center justify-center p-4">
        <EmptyState class="w-full max-w-[380px] border-0 !bg-transparent" :title="$t('还没有打开网页')" :description="browser ? $t('员工要看网页时会自己打开，你也可以先开一个。') : $t('员工要看网页时会自己打开。')">
          <template #icon><Globe :stroke-width="1.5" /></template>
          <template v-if="browser" #action><button type="button" :class="PRIMARY" :disabled="actions.addTab.isPending.value" data-tab-first @click="add(browser.id)"><Plus class="size-4" :stroke-width="1.8" />{{ $t("新标签页") }}</button></template>
        </EmptyState>
      </div>
      <div v-else ref="stage" :class="['scroll-thin flex min-h-0 min-w-0 flex-1', zoomed ? 'overflow-auto overscroll-contain' : 'overflow-hidden']" data-browser-screen @pointerdown.capture="bar?.flush()" @click="onStage">
        <LiveStage v-if="tab && live && width" :key="tab.id" :view="view" :width="width" :height="Math.floor(width / ratio)" :pan="zoomed" :dim="phase === 'reconnecting'" :class="phone || small ? 'm-auto' : 'mx-auto mt-3 self-start rounded-lg'" @leave="leaveStage" />
      </div>
      <StageNote v-if="browser && phase && phase !== 'live'" :browser="browser" :phase="phase" :unused="!list.length" :busy="actions.open.isPending.value" @open="reopen" />
      <Loading v-else-if="live && tab && !view.frame.value" class="pointer-events-none absolute inset-0" />
      <button v-if="nudge || (tight && request)" type="button" class="absolute bottom-3 left-1/2 flex h-9 -translate-x-1/2 items-center gap-1.5 whitespace-nowrap rounded-full bg-primary px-4 text-[13px] font-medium text-primary-foreground shadow-lg" data-browser-nudge @click="emit('enlarge')"><Maximize2 class="size-3.5" :stroke-width="2" />{{ $t("放大更好点") }}</button>
    </div>

    <template v-if="touch && tab && live">
      <TypeBar v-if="typing" ref="bar" @send="send" @close="typing = false" />
      <footer v-else :class="['flex shrink-0 items-center gap-0.5 border-t bg-panel px-2', phone ? 'box-content h-14 pb-[var(--safe-bottom)]' : 'h-12']" data-browser-tools>
        <template v-if="phone">
          <button type="button" :aria-label="$t('后退')" :class="TOOL" :disabled="!view.page.value?.canBack" @click="view.send({ type: 'back' })"><ArrowLeft :stroke-width="1.8" /></button>
          <button type="button" :aria-label="$t('刷新')" :class="TOOL" :disabled="!view.page.value" @click="view.send({ type: 'reload' })"><RotateCw :stroke-width="1.8" /></button>
        </template>
        <p class="min-w-0 flex-1 truncate px-1 text-center text-[13px] text-muted-foreground" data-browser-doing>{{ located?.tab.who && !request ? `${tabUser(located.browser, located.tab)} ${located.tab.doing}` : "" }}</p>
        <button type="button" :aria-label="$t('键盘')" :class="TOOL" data-browser-keyboard @click="typing = true"><Keyboard :stroke-width="1.8" /></button>
        <button v-if="phone" type="button" :aria-label="zoomed ? $t('缩小') : $t('放大')" :class="TOOL" data-browser-zoom @click="zoomed = !zoomed"><ZoomOut v-if="zoomed" :stroke-width="1.8" /><ZoomIn v-else :stroke-width="1.8" /></button>
      </footer>
    </template>
  </section>
</template>
