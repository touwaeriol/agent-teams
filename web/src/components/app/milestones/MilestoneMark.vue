<script setup lang="ts">
// The round mark before a milestone: ✓ done, a dot under way, a ring to do, a dashed ring for the tasks without one (null).
import { Check } from "lucide-vue-next";
import type { MilestoneStatus } from "./milestones";

defineProps<{ status: MilestoneStatus | null }>();
</script>

<template>
  <span class="flex size-4 shrink-0 items-center justify-center" aria-hidden="true">
    <span v-if="status === 'done'" class="flex size-4 items-center justify-center rounded-full bg-ok text-white dark:text-background"><Check class="size-2.5" :stroke-width="3.2" /></span>
    <span v-else-if="status === 'doing'" class="flex size-4 items-center justify-center rounded-full bg-info/15 ring-1 ring-inset ring-info"><span class="size-2 rounded-full bg-info" /></span>
    <span v-else :class="['size-3.5 rounded-full border-[1.5px]', status ? 'border-input' : 'border-dashed border-muted-foreground/60']" />
  </span>
</template>
