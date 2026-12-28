<script setup lang="ts" generic="T extends string">
/** One choice out of a few, each a card with a radio mark, a name and what it means; none is marked for a value not among them. */
import { cn } from "@/lib/utils";

defineProps<{ options: readonly { value: T; label: string; hint: string }[]; value: T | undefined; label: string }>();
const emit = defineEmits<{ change: [value: T] }>();
</script>

<template>
  <div role="radiogroup" :aria-label="label" class="grid gap-2">
    <button
      v-for="o in options"
      :key="o.value"
      type="button"
      role="radio"
      :aria-checked="o.value === value"
      :data-option="o.value"
      :class="cn('flex items-start gap-2.5 rounded-xl border p-3 text-left text-[13px] transition-colors', o.value === value ? 'border-foreground bg-background' : 'border-border bg-panel hover:bg-raised')"
      @click="o.value !== value && emit('change', o.value)"
    >
      <span :class="cn('mt-0.5 flex size-4 shrink-0 items-center justify-center rounded-full border', o.value === value ? 'border-foreground bg-foreground' : 'border-muted-foreground/50')">
        <span v-if="o.value === value" class="size-1.5 rounded-full bg-background" />
      </span>
      <span class="flex min-w-0 flex-1 flex-col gap-0.5">
        <span class="font-medium leading-5">{{ o.label }}</span>
        <span class="text-xs leading-4 text-muted-foreground">{{ o.hint }}</span>
      </span>
    </button>
  </div>
</template>
