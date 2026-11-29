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
// Checked once per thread opened (the page is reused across threads and projects), on its first settled thread list;
// after render, so the list is the new project's.
const threads = useThreads(pid);
const opened = computed(() => `${pid.value}/${openNo.value}`);
let pending: string | null = null;
watch(
  [opened, () => (threads.isFetching.value ? undefined : threads.data.value)],
  ([at, list], prev) => {
    if (at !== prev?.[0]) pending = restoredEntry(router.options.history) ? at : null;
    if (pending !== at || !list) return;
    pending = null;
    if (threadGone(list, openNo.value)) void router.replace(`/projects/${pid.value}`);
  },
  { immediate: true, flush: "post" },
);
</script>

<template>
  <Main v-if="wide" :open-no="openNo" :view="view" />
  <ThreadPage v-else />
</template>
