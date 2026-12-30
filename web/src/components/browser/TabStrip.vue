<script setup lang="ts">
// The open browser's tabs of this task: the mark of who uses each, the page, and a dot where something goes on (green) or
// the user is waited for (orange). + opens a tab of the user's own.
import { Plus, X } from "lucide-vue-next";
import { nextTick, ref, watch } from "vue";
import type { BrowserTab, BrowserView } from "@/api/views";
import { $t } from "@/i18n";
import { lookOf, tabMark, tabTitle, tabUser } from "@/lib/browser/browsers";

const props = defineProps<{ browser: BrowserView; list: BrowserTab[]; current: string | undefined }>();
const emit = defineEmits<{ select: [id: string]; add: []; close: [id: string] }>();
const strip = ref<HTMLElement | null>(null);
watch(
  () => props.current,
  async () => {
    await nextTick();
    const el = strip.value?.querySelector<HTMLElement>("[data-current]");
    if (el && strip.value) strip.value.scrollLeft = el.offsetLeft - (strip.value.clientWidth - el.offsetWidth) / 2;
  },
  { immediate: true },
);
/** A session has one employee: only the user's own tabs are marked. */
const marked = (t: BrowserTab) => !t.who || props.browser.kind !== "session";
const markTone = (t: BrowserTab) => (!t.who ? "bg-info/15 text-info" : t.asking ? "bg-warn/15 text-warn" : "bg-accent text-foreground/80");
const live = () => props.browser.phase === "live";
</script>

<template>
  <div class="flex min-w-0 items-center bg-sidebar pr-1.5">
    <div ref="strip" role="tablist" :aria-label="$t('标签页')" class="relative flex min-w-0 gap-1 overflow-x-auto pl-2 pt-1 [scrollbar-width:none]" data-tab-strip>
      <span v-for="t in list" :key="t.id" :data-current="t.id === current ? '' : undefined" :class="['flex h-8 min-w-[116px] max-w-[200px] shrink items-center rounded-t-lg text-xs', t.id === current ? 'bg-panel text-foreground' : 'text-muted-foreground hover:bg-raised']">
        <button type="button" role="tab" :aria-selected="t.id === current" :title="`${tabTitle(t)} · ${tabUser(browser, t)}`" class="flex h-full min-w-0 flex-1 items-center gap-1.5 px-2" :data-tab="t.id" @click="emit('select', t.id)">
          <span v-if="marked(t)" :class="['max-w-[72px] shrink-0 truncate rounded px-1 text-[11px] font-medium leading-[18px]', markTone(t)]">{{ tabMark(browser, t) }}</span>
          <span class="min-w-0 flex-1 truncate text-left">{{ tabTitle(t) }}</span>
          <span v-if="live() && (t.busy || t.asking)" :class="['size-1.5 shrink-0 rounded-full', lookOf(browser, t).dot, !t.asking && 'motion-on:animate-pulse']" aria-hidden="true" />
        </button>
        <button v-if="!t.who" type="button" :aria-label="$t('关闭标签页')" class="mr-1 flex size-5 shrink-0 items-center justify-center rounded hover:bg-accent" data-tab-close @click="emit('close', t.id)"><X class="size-3" :stroke-width="2" /></button>
      </span>
    </div>
    <button v-if="live()" type="button" :aria-label="$t('新标签页')" :title="$t('新标签页')" class="tap-area ml-1 flex size-7 shrink-0 items-center justify-center rounded-lg text-muted-foreground hover:bg-raised hover:text-foreground" data-tab-add @click="emit('add')"><Plus class="size-4" :stroke-width="1.8" /></button>
  </div>
</template>
