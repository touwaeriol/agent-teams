<script setup lang="ts">
/** A browser's icon by kind: the project's, a task's own (a phone when it acts as one), incognito. */
import { AppWindow, Globe, HatGlasses, Smartphone } from "lucide-vue-next";
import { computed } from "vue";
import type { BrowserView } from "@/api/views";
import { isPhone } from "@/lib/browser/browsers";

const props = defineProps<{ browser: BrowserView | undefined }>();
const icon = computed(() => {
  if (!props.browser || props.browser.kind === "project") return Globe;
  if (props.browser.kind === "incognito") return HatGlasses;
  return isPhone(props.browser) ? Smartphone : AppWindow;
});
</script>

<template><component :is="icon" :stroke-width="1.8" aria-hidden="true" /></template>
