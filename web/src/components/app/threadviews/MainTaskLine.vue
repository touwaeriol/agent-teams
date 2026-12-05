<script setup lang="ts">
/** A main task of a thread from before sub-agents, read only (#119). */
import type { MainTaskStatus } from "@/api/views";
import { cn } from "@/lib/utils";
import CheckMark from "../CheckMark.vue";

defineProps<{ title: string; status: MainTaskStatus }>();
</script>

<template>
  <span class="flex items-center gap-2.5 text-[13px]">
    <CheckMark :status="status" />
    <span :class="cn('min-w-0 flex-1', status === 'done' && 'text-[#8A877F] line-through')">{{ title }}</span>
  </span>
</template>
