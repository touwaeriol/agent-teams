<script setup lang="ts">
/**
 * The locate arrow beside the pending-cards tray: ↑ / ↓ toward the card it goes to next, ◎ 在屏幕上
 * when that card is on screen, a spinner (再点取消) while older pages load for it; `seq` is which
 * card it stands on (「2/3」). A small button in the tray's row, a round one on phones.
 */
import { ArrowDown, ArrowUp, LocateFixed } from "lucide-vue-next";
import { computed } from "vue";
import type { Place } from "@/lib/cardPlace";
import { cn } from "@/lib/utils";
import Spin from "../Spin.vue";

const props = defineProps<{ place: Place | "busy"; text: string; seq: string; title: string; round?: boolean }>();
const emit = defineEmits<{ click: [] }>();
const icon = computed(() => ({ above: ArrowUp, below: ArrowDown, here: LocateFixed })[props.place === "busy" ? "above" : props.place]);
</script>

<template>
  <button
    type="button"
    :title="title"
    :aria-label="title"
    :class="
      cn(
        'relative flex shrink-0 items-center justify-center gap-1 border bg-white tabular-nums text-[#B4530B] hover:bg-[#FBE9DA]',
        round ? 'size-10 rounded-full' : 'h-7 rounded-lg px-2 text-[12.5px]',
        place === 'here' ? 'border-dashed border-[#E0B48C]' : 'border-[#F0C9A8]',
        (place === 'here' || place === 'busy') && 'text-muted-foreground',
      )
    "
    :data-locate-arrow="place"
    @click="emit('click')"
  >
    <Spin v-if="place === 'busy'" color="#8A877F" :size="11" />
    <component :is="icon" v-else :class="round ? 'size-[18px]' : 'size-3.5'" :stroke-width="2" />
    <span v-if="text && !round">{{ text }}</span>
    <span v-if="seq && !round" data-locate-seq>{{ seq }}</span>
    <span v-if="seq && round" class="absolute -bottom-1.5 left-1/2 -translate-x-1/2 rounded-full bg-[#C2570C] px-1 text-[10px] leading-[14px] text-white" data-locate-seq>{{ seq }}</span>
  </button>
</template>
