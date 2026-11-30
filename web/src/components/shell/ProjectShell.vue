<script setup lang="ts">
/**
 * Project pages: the project sidebar, plus the user's and the project's live event streams. A full-screen page
 * (route meta.full: a deliverable, the office) hides the desktop sidebar and the tab bar; the phone drawer stays.
 */
import { computed } from "vue";
import { useRoute } from "vue-router";
import { useProjectEvents, useUserEvents } from "@/api/sse";
import type { UserView } from "@/api/views";
import ProjectSidebar from "./ProjectSidebar.vue";
import MobileTabBar from "./MobileTabBar.vue";
import ShellFrame from "./ShellFrame.vue";

defineProps<{ me: UserView }>();
const route = useRoute();
const pid = computed(() => (typeof route.params.pid === "string" ? route.params.pid : undefined));
useUserEvents(true);
useProjectEvents(pid);
const full = computed(() => route.meta.full === true);
</script>

<template>
  <ShellFrame>
    <template #nav="{ close }"><ProjectSidebar v-if="!full || close" :me="me" @navigate="close?.()" /></template>
    <template #bottom><MobileTabBar v-if="!full" /></template>
  </ShellFrame>
</template>
