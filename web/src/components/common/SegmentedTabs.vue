<script setup lang="ts" generic="T extends string">
// A few views of one thing (design #107 §5): the iOS segmented control (a sliding thumb on a grey track), Material 3
// primary tabs on Android (an underline under the active label), and elsewhere the pill switch we had. `v-model`.
// `fit`: each tab as wide as its label instead of equal shares, for a tight bar; the active tab is then drawn itself.
import { haptic } from "@/lib/haptics";
import { usePlatform, type Platform } from "@/lib/platform";
import { cn } from "@/lib/utils";
import { computed } from "vue";

const props = defineProps<{ items: readonly { id: T; label: string }[]; ariaLabel: string; fit?: boolean; class?: string }>();
const model = defineModel<T>({ required: true });
const { platform } = usePlatform();
const index = computed(() => Math.max(0, props.items.findIndex((i) => i.id === model.value)));

/** Track, tab and active tab per platform; `thumb` is the sliding piece (none on desktop, where the tab itself fills). */
const LOOK: Record<Platform, { track: string; tab: string; on: string; off: string; thumb?: string; fit?: { track: string; tab: string; on: string } }> = {
  ios: {
    track: "relative grid h-8 auto-cols-fr grid-flow-col rounded-[9px] bg-raised p-0.5",
    tab: "relative z-[1] min-w-0 truncate px-2 text-[13px] transition-colors",
    on: "font-semibold text-foreground",
    off: "text-foreground/80",
    thumb: "absolute inset-y-0.5 rounded-[7px] bg-panel shadow-[0_3px_8px_rgba(0,0,0,0.12),0_1px_1px_rgba(0,0,0,0.04)] transition-[left] duration-200 ease-out",
    fit: { track: "flex", tab: "flex-auto rounded-[7px]", on: "bg-panel shadow-[0_3px_8px_rgba(0,0,0,0.12),0_1px_1px_rgba(0,0,0,0.04)]" },
  },
  android: {
    track: "relative grid h-12 auto-cols-fr grid-flow-col border-b",
    tab: "relative min-w-0 truncate px-3 text-[14px] font-medium transition-colors active:bg-muted",
    on: "text-primary",
    off: "text-muted-foreground",
    thumb: "absolute bottom-0 h-[3px] rounded-t-[3px] bg-primary transition-[left] duration-200 ease-out",
    fit: { track: "flex", tab: "flex-auto px-2", on: "after:absolute after:bottom-0 after:left-1/2 after:w-[calc(100%-32px)] after:min-w-5 after:-translate-x-1/2 after:h-[3px] after:rounded-t-[3px] after:bg-primary" },
  },
  desktop: {
    track: "flex h-9 items-center rounded-full bg-raised p-[3px]",
    // 14px beside the label, 10 of them (before / after) given up before a longer translation wraps or runs out.
    tab: "flex h-[30px] min-w-0 items-center justify-center whitespace-nowrap rounded-full px-1 text-[13px] transition-colors before:w-2.5 before:shrink after:w-2.5 after:shrink",
    on: "bg-panel font-medium text-foreground shadow-[0_1px_2px_rgba(0,0,0,0.08)]",
    off: "text-muted-foreground",
  },
};
const look = LOOK[platform];
const fit = props.fit ? look.fit : undefined;
/** The thumb's place: one equal share of the track (inside its 2px padding on iOS; Android's underline spans the label's share less 16px). */
const thumbStyle = computed(() => {
  const n = props.items.length || 1;
  const pad = platform === "ios" ? 2 : 0;
  const inset = platform === "android" ? 16 : 0;
  return { width: `calc((100% - ${pad * 2}px) / ${n} - ${inset * 2}px)`, left: `calc(${pad}px + (100% - ${pad * 2}px) * ${index.value} / ${n} + ${inset}px)` };
});
function pick(id: T) {
  if (id === model.value) return;
  if (platform !== "desktop") haptic("selection");
  model.value = id;
}
</script>

<template>
  <div role="tablist" :aria-label="ariaLabel" :class="cn(look.track, fit?.track, $props.class)" :data-segmented="platform">
    <span v-if="look.thumb && !fit" :class="look.thumb" :style="thumbStyle" aria-hidden="true" />
    <button v-for="t in items" :key="t.id" type="button" role="tab" :aria-selected="model === t.id" :class="cn(look.tab, fit?.tab, model === t.id ? [look.on, fit?.on] : look.off)" @click="pick(t.id)">
      {{ t.label }}
    </button>
  </div>
</template>
