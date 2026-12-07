<script setup lang="ts">
/** A channel type's small square icon (OpenAI: green O, 豆包: blue 豆). */
import { computed } from "vue";
import { typeIcon } from "@/lib/voice/channels";

const props = defineProps<{ type: string; name?: string }>();
const icon = computed(() => typeIcon(props.type, props.name));
</script>

<template>
  <span aria-hidden="true" class="inline-flex size-[18px] shrink-0 items-center justify-center rounded-[5px] text-[11px] font-semibold leading-none text-white" :style="{ background: icon.color }">{{ icon.letter }}</span>
</template>
