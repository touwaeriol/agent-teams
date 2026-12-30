<script setup lang="ts">
// Loads the picture (BrowserHost) once there is one to show: most consoles have no browser service and never need it.
import { computed, defineAsyncComponent, ref, watch } from "vue";
import { useRoute } from "vue-router";
import { useMe } from "@/api/queries";
import { useProjectUiStore } from "@/stores/projectUi";
import { useHelpRequests, viewer } from "./viewer";

const BrowserHost = defineAsyncComponent(() => import("./BrowserHost.vue"));
const route = useRoute();
const store = useProjectUiStore();
const me = useMe();
const requests = useHelpRequests();
const leftOpen = computed(() => typeof route.params.pid === "string" && Boolean(store.of(me.data.value?.id, route.params.pid).browserOpen));
const needed = ref(false);
watch(
  () => viewer.value.on || requests.value.length > 0 || Boolean(route.query.browser) || leftOpen.value,
  (on) => on && (needed.value = true),
  { immediate: true },
);
</script>

<template><BrowserHost v-if="needed" /></template>
