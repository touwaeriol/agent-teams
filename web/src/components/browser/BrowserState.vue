<script setup lang="ts">
/** A browser's state in a word: a dot (or a spinner) and 操作中 / 等你登录 / 排队中 … */
import Spinner from "@/components/common/Spinner.vue";
import type { Look } from "@/lib/browser/browsers";
import { cn } from "@/lib/utils";

defineProps<{ look: Look; class?: string }>();
</script>

<template>
  <span :class="cn('inline-flex shrink-0 items-center gap-1.5 whitespace-nowrap text-xs font-medium', look.tone, $props.class)" data-browser-state>
    <Spinner v-if="look.spin" class="size-2.5" decorative />
    <span v-else :class="['size-1.5 rounded-full', look.dot]" aria-hidden="true" />
    {{ look.label }}
  </span>
</template>
