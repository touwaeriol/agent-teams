<script setup lang="ts">
// /projects/:pid/threads/:no(/:tab): on wide screens the main board with this thread open in the
// right panel (the tab names a view open over the chat); narrower screens get the thread page.
import { computed, watch } from "vue";
import { useRoute, useRouter } from "vue-router";
import { useThreads } from "@/api/queries";
import { detailViewOf } from "@/components/app/thread/detail";
import { restoredEntry, threadGone } from "@/components/shell/lastBoard";
import { useMedia } from "@/lib/media";
import Main from "./Main.vue";
import ThreadPage from "./ThreadPage.vue";

const route = useRoute();
const router = useRouter();
const wide = useMedia("(min-width: 1024px)");
const pid = computed(() => String(route.params.pid ?? ""));
const openNo = computed(() => Number(route.params.no) || null);
const view = computed(() => detailViewOf(route.params.tab));

// Back on a remembered thread (lastBoard) that was deleted or archived since: the list, not a "not found" page.
// Checked once, on the first settled thread list.
const threads = useThreads(pid);
let pending = restoredEntry(router.options.history);
watch(
  () => (threads.isFetching.value ? undefined : threads.data.value),
  (list) => {
    if (!pending || !list) return;
    pending = false;
    if (threadGone(list, openNo.value)) void router.replace(`/projects/${pid.value}`);
  },
  { immediate: true },
);
</script>

<template>
  <Main v-if="wide" :open-no="openNo" :view="view" />
  <ThreadPage v-else />
</template>
