<script setup lang="ts">
/**
 * One foldable line of the chat, shared by system events and relay cards: an icon, the line
 * itself (default slot), the time and a chevron at the right; unfolding shows the body slot
 * indented behind a rule. `below` stays visible either way (a quote, a link of an unfoldable line).
 */
import { ChevronRight } from "lucide-vue-next";
import type { Component } from "vue";
import { cn } from "@/lib/utils";

withDefaults(defineProps<{ icon: Component; tone?: string; time?: string; foldable?: boolean }>(), { tone: undefined, time: undefined, foldable: true });
const open = defineModel<boolean>("open", { default: false });
</script>

<template>
  <div class="flex min-w-0 flex-col gap-1.5 text-[13px]">
    <component
      :is="foldable ? 'button' : 'div'"
      :type="foldable ? 'button' : undefined"
      :aria-expanded="foldable ? open : undefined"
      :class="cn('-mx-1.5 flex min-h-8 min-w-0 items-center gap-1.5 rounded-lg px-1.5 text-left text-muted-foreground sm:min-h-[26px]', foldable && 'hover:bg-raised/60 hover:text-foreground')"
      @click="foldable && (open = !open)"
    >
      <component :is="icon" aria-hidden="true" :class="cn('size-3.5 shrink-0', tone)" :stroke-width="1.8" />
      <slot />
      <span class="ml-auto flex shrink-0 items-center gap-1.5 pl-2.5">
        <span v-if="time" class="text-xs tabular-nums text-muted-foreground/70">{{ time }}</span>
        <ChevronRight v-if="foldable" aria-hidden="true" :class="cn('size-3.5 text-muted-foreground/70 transition-transform', open && 'rotate-90')" />
      </span>
    </component>
    <slot name="below" />
    <div v-if="foldable && open" class="ml-5 border-l-2 border-[#E7E4DD] py-0.5 pl-3 dark:border-border"><slot name="body" /></div>
  </div>
</template>
