<script setup lang="ts">
// A small window over the app. Drag it by its header, resize it by a corner, put it away as a round icon or enlarge it over
// the whole app; it stays while the user goes to other pages and never rests on a message box, also when it came up by
// itself while the user types there (it takes no focus).
import { Maximize2, Minimize2, Minus, X } from "lucide-vue-next";
import { computed, watch } from "vue";
import { useRoute } from "vue-router";
import { useBrowsers } from "@/api/queries";
import IconButton from "@/components/common/IconButton.vue";
import { $t } from "@/i18n";
import { helpLine, located, lookOf, resolve } from "@/lib/browser/browsers";
import { heightOf } from "@/lib/browser/floating";
import type { Shape } from "@/lib/browser/requests";
import { useProjectUi } from "@/stores/projectUi";
import BrowserIcon from "./BrowserIcon.vue";
import BrowserPane from "./BrowserPane.vue";
import { useFloating } from "./useFloating";
import { useWaitingHelp, viewer } from "./viewer";

const route = useRoute();
const { ui, update } = useProjectUi(() => viewer.value.pid);
const { waiting, close, putAway } = useWaitingHelp();
const { rect, icon, later, move, resize, moveIcon, clicked } = useFloating(
  () => ({ window: ui.value.browserWindow, icon: ui.value.browserIcon }),
  (at) => update({ ...(at.window && { browserWindow: at.window }), ...(at.icon && { browserIcon: at.icon }) }),
);
watch(() => [route.path, viewer.value.shape], later);

const large = computed(() => viewer.value.shape === "large");
const shape = (s: Shape) => (viewer.value = { ...viewer.value, shape: s });
const select = (key: string) => (viewer.value = { ...viewer.value, key });
const enlarge = () => shape(large.value ? "small" : "large");
const style = computed(() => (large.value ? undefined : { left: `${rect.value.x}px`, top: `${rect.value.y}px`, width: `${rect.value.w}px`, height: `${heightOf(rect.value.w)}px` }));

const onBar = (e: Event) => {
  const el = e.target as HTMLElement;
  return Boolean(el.closest("[data-view-bar]")) && !el.closest("button, input");
};
const drag = (e: PointerEvent) => !large.value && onBar(e) && move(e);
/** Keys pressed here are not the app's: a dialog under the window stays open. Esc in the page or a field is theirs. */
function onKey(e: KeyboardEvent) {
  e.stopPropagation();
  if (e.key === "Escape" && large.value && !(e.target as HTMLElement).closest("textarea, input")) shape("small");
}

/** Another employee needs help while the user looks at something else: only said, the picture stays. */
const other = computed(() => (viewer.value.ask ? undefined : waiting.value.find((r) => r.tab !== viewer.value.key)));
const goOther = () => other.value && (viewer.value = { ...viewer.value, cid: other.value.cid, pid: other.value.pid, key: other.value.tab });
const { data: otherList } = useBrowsers(() => other.value?.cid);
const otherLine = computed(() => other.value && helpLine(other.value, located(otherList.value).find((l) => l.tab.id === other.value?.tab)));

const { data } = useBrowsers(() => viewer.value.cid);
const shown = computed(() => resolve(data.value, viewer.value.key));
const look = computed(() => shown.value.browser && lookOf(shown.value.browser, shown.value.tab));
</script>

<template>
  <div v-if="viewer.shape === 'icon'" class="at-float group fixed" :style="{ left: `${icon.x}px`, top: `${icon.y}px` }" data-browser-layer>
    <button
      type="button"
      :aria-label="look ? $t('打开浏览器画面：{state}', { state: look.label }) : $t('打开浏览器画面')"
      :title="look?.label"
      class="relative flex size-12 touch-none items-center justify-center rounded-full border bg-panel shadow-[0_6px_20px_-6px_rgba(0,0,0,0.35)] hover:bg-raised"
      data-float-icon
      @pointerdown="moveIcon"
      @click="clicked() && shape('small')"
    >
      <BrowserIcon :browser="shown.browser" class="size-5" />
      <span v-if="look" :class="['absolute right-0.5 top-0.5 size-2.5 rounded-full ring-2 ring-panel', look.dot, shown.tab?.busy && 'motion-on:animate-pulse']" aria-hidden="true" />
    </button>
    <button type="button" :aria-label="$t('关闭画面')" class="absolute -right-1.5 -top-1.5 hidden size-5 items-center justify-center rounded-full border bg-panel text-muted-foreground shadow-sm hover:text-foreground focus-visible:flex group-hover:flex" @click="close"><X class="size-3" :stroke-width="2" /></button>
  </div>
  <template v-else>
    <div v-if="large" class="at-float fixed inset-0 bg-black/35" data-browser-layer data-float-scrim @click="shape('small')" />
    <div :class="['at-float float-window fixed rounded-xl border bg-panel shadow-[0_18px_50px_-12px_rgba(0,0,0,0.4)]', large && 'inset-6']" :style="style" data-browser-layer data-float-window @pointerdown="drag" @dblclick="onBar($event) && enlarge()" @keydown="onKey">
      <BrowserPane :class="['overflow-hidden rounded-[11px]', !large && '[&_[data-view-bar]]:cursor-move']" :cid="viewer.cid" :at="viewer.key" :small="!large" @select="select" @enlarge="shape('large')" @done="shape('small')">
        <template #controls>
          <IconButton :label="large ? $t('缩小') : $t('放大')" data-float-large @click="enlarge"><Minimize2 v-if="large" :stroke-width="1.8" class="!size-4" /><Maximize2 v-else :stroke-width="1.8" class="!size-4" /></IconButton>
          <IconButton :label="$t('收起成图标')" class="-ml-1" data-float-put-away @click="putAway"><Minus :stroke-width="1.8" /></IconButton>
          <IconButton :label="$t('关闭画面')" class="-ml-1" data-browser-close @click="close"><X :stroke-width="1.8" /></IconButton>
        </template>
      </BrowserPane>
      <button v-if="otherLine" type="button" class="absolute bottom-3 left-1/2 flex h-10 max-w-[calc(100%-24px)] -translate-x-1/2 items-center gap-3 whitespace-nowrap rounded-full border bg-popover pl-4 pr-1.5 text-[13px] shadow-[0_8px_24px_-6px_rgba(0,0,0,0.4)]" data-help-other @click="goOther">
        <span class="size-1.5 shrink-0 rounded-full bg-warn" /><span class="truncate">{{ otherLine }}</span><span class="flex h-7 shrink-0 items-center rounded-full bg-primary px-3 text-primary-foreground">{{ $t("去看") }}</span>
      </button>
      <template v-if="!large">
        <span class="absolute -bottom-1.5 -left-1.5 size-5 cursor-nesw-resize touch-none" data-float-resize="l" @pointerdown.stop="(e) => resize(e, 'l')" />
        <span class="absolute -bottom-1.5 -right-1.5 size-5 cursor-nwse-resize touch-none" data-float-resize="r" @pointerdown.stop="(e) => resize(e, 'r')" />
      </template>
    </div>
  </template>
</template>

<style scoped>
.float-window { animation: float-in 0.22s ease-out; }
@keyframes float-in { from { opacity: 0; transform: translateY(14px) scale(0.98); } }
html[data-motion="reduce"] .float-window { animation: none; }
</style>
