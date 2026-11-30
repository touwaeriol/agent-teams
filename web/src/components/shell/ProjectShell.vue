<script setup lang="ts">
/**
 * Project pages: the project sidebar, plus the user's and the project's live event streams. A full-screen page
 * (route meta.full: a deliverable, the office) hides the desktop sidebar; the phone drawer stays. Phones have no
 * bottom tab bar: every entry is in the drawer (#81 D3).
 */
import { computed } from "vue";
import { useRoute } from "vue-router";
import { useProjectEvents, useUserEvents } from "@/api/sse";
import type { UserView } from "@/api/views";
import ProjectSidebar from "./ProjectSidebar.vue";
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
  </ShellFrame>
</template>
