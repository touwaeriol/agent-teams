<script setup lang="ts">
// A project's milestones as one bar, a piece each (the project cards and the phone's project list).
import { cn } from "@/lib/utils";
import { MILESTONE_BAR, type MilestoneStatus } from "./milestones";

defineProps<{ segments: MilestoneStatus[]; class?: string }>();
</script>

<template>
  <span :class="cn('flex items-center gap-1', $props.class)" aria-hidden="true" data-milestone-bar>
    <span v-for="(s, i) in segments" :key="i" :class="cn('h-1 flex-1 rounded-full', MILESTONE_BAR[s])" />
  </span>
</template>
