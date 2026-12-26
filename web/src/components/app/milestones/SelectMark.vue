<script setup lang="ts">
// The checkbox that takes a row's round mark's place: a button of its own over the row (18px, a finger-sized area around it).
import { Check, Minus } from "lucide-vue-next";
import type { Check as State } from "./taskSelect";

defineProps<{ state: State; label: string }>();
</script>

<template>
  <button
    type="button"
    role="checkbox"
    :aria-checked="state === 'some' ? 'mixed' : state === 'all'"
    :aria-label="label"
    class="flex size-8 items-center justify-center rounded-md focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
  >
    <span :class="['flex size-4 items-center justify-center rounded-[5px] border-[1.5px] transition-colors', state === 'none' ? 'border-muted-foreground/60 bg-panel hover:border-foreground' : 'border-info bg-info text-white dark:text-background']">
      <Check v-if="state === 'all'" class="size-3" :stroke-width="3.2" />
      <Minus v-else-if="state === 'some'" class="size-3" :stroke-width="3.2" />
    </span>
  </button>
</template>
