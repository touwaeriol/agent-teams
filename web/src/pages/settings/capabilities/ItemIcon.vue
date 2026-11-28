<script setup lang="ts">
// The picture of a skill or MCP server: its uploaded icon, the web's own picture for the shipped
// built-ins, or a letter tile colored by its name.
import { FileText, Palette } from "lucide-vue-next";
import { computed, type Component } from "vue";
import { tile } from "./caps";

const props = withDefaults(defineProps<{ name: string; icon?: string; builtin?: boolean; size?: number }>(), { icon: "", builtin: false, size: 36 });
const BUILTIN: Record<string, { icon: Component; bg: string; fg: string }> = {
  design: { icon: Palette, bg: "#FBE9E1", fg: "#C2410C" },
  docs: { icon: FileText, bg: "#E1EEF7", fg: "#1D6FA5" },
};
const shipped = computed(() => (props.builtin && !props.icon ? BUILTIN[props.name] : undefined));
const letter = computed(() => tile(props.name));
const box = computed(() => ({ width: `${props.size}px`, height: `${props.size}px`, borderRadius: `${Math.round(props.size / 4)}px` }));
</script>

<template>
  <img v-if="icon" :src="icon" alt="" :style="box" class="shrink-0 object-cover shadow-[inset_0_0_0_1px_rgba(31,30,28,.06)]" />
  <span v-else-if="shipped" aria-hidden="true" :style="{ ...box, background: shipped.bg, color: shipped.fg }" class="inline-flex shrink-0 items-center justify-center">
    <component :is="shipped.icon" :size="Math.round(size / 2)" :stroke-width="1.8" />
  </span>
  <span
    v-else
    aria-hidden="true"
    :style="{ ...box, background: letter.bg, color: letter.fg, fontSize: `${Math.round(size * 0.42)}px` }"
    class="inline-flex shrink-0 items-center justify-center font-semibold"
    >{{ letter.letter }}</span
  >
</template>
