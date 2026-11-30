<script setup lang="ts">
import { $t } from "@/i18n";
/** The ☰ button pages put in their header (a 40×40 round button); only visible on phones. */
import { Menu } from "lucide-vue-next";
import { cn } from "@/lib/utils";
import { ROUND_BUTTON, useShell } from "./shell";

defineProps<{ class?: string }>();
const { openNav } = useShell();
</script>

<template>
  <button
    type="button"
    :aria-label="$t('打开侧栏')"
    :class="cn(ROUND_BUTTON, 'md:hidden', $props.class)"
    @click="openNav"
  >
    <Menu class="size-5" :stroke-width="1.8" />
  </button>
</template>
