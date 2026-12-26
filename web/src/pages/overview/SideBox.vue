<script setup lang="ts">
// A box in the home's side column: title (with an optional count), a link or a note on the right, its content.
import { ChevronRight } from "lucide-vue-next";
import { RouterLink } from "vue-router";

defineProps<{ title: string; count?: number; to?: string; link?: string; note?: string }>();
</script>

<template>
  <section class="flex flex-col gap-2 rounded-xl border bg-panel p-4">
    <div class="flex items-center justify-between gap-2">
      <h2 class="flex items-center gap-1.5 text-sm font-semibold">
        {{ title }}
        <span v-if="count" class="flex h-[18px] min-w-[18px] items-center justify-center rounded-full bg-warn/15 px-1.5 text-[11px] text-warn">{{ count }}</span>
      </h2>
      <RouterLink v-if="to" :to="to" class="tap-area inline-flex items-center gap-0.5 text-xs text-muted-foreground transition-colors hover:text-foreground hover:underline">
        {{ link }}<ChevronRight class="size-3.5" :stroke-width="1.8" />
      </RouterLink>
      <span v-else-if="note" class="text-xs text-muted-foreground">{{ note }}</span>
    </div>
    <slot />
  </section>
</template>
