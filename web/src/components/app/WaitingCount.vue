<script setup lang="ts">
// How many things of a project wait on the user, as an orange count; nothing at 0.
import { $t } from "@/i18n";

defineProps<{ count: number }>();
</script>

<template>
  <span v-if="count > 0" class="flex h-5 min-w-5 shrink-0 items-center justify-center rounded-full bg-[#C2570C] px-1.5 text-xs font-semibold text-white" :aria-label="$t('{n} 件等你处理', { n: count })">{{ count }}</span>
</template>
