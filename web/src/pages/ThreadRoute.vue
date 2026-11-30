<script setup lang="ts">
// The project board's addresses (router.ts `board`): /projects/:pid, /projects/:pid/settings[/:section] and
// /projects/:pid/threads/:no(/:tab). Main with no thread open, or on wide screens with this thread open in the right
// panel (the tab names a view open over the chat); narrower screens get the thread page for a thread.
// One component for all of them, so opening or closing a thread does not remount the board.
import { useQueryClient } from "@tanstack/vue-query";
import { computed, watch } from "vue";
import { useRoute, useRouter } from "vue-router";
import { keys, useThreads } from "@/api/queries";
import type { UserView } from "@/api/views";
import { detailViewOf } from "@/components/app/thread/detail";
import { restoredEntry, threadGone } from "@/components/shell/lastBoard";
import { useMedia } from "@/lib/media";
import { useMountOnce } from "@/lib/mountOnce";
import { forgetThread } from "@/lib/recentNav";
import Main from "./Main.vue";
import ThreadPage from "./ThreadPage.vue";

const route = useRoute();
const router = useRouter();
const qc = useQueryClient();
const wide = useMedia("(min-width: 1024px)");
const pid = computed(() => String(route.params.pid ?? ""));
const openNo = computed(() => Number(route.params.no) || null);
const view = computed(() => detailViewOf(route.params.tab));
const mainActive = computed(() => wide.value || !openNo.value);
const mainMounted = useMountOnce(() => mainActive.value);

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
    if (pending !== at || !list || openNo.value === null) return;
    pending = null;
    if (threadGone(list, openNo.value)) {
      forgetThread(qc.getQueryData<UserView | null>(keys.me)?.id, pid.value, openNo.value);
      void router.replace(`/projects/${pid.value}`);
    }
  },
  { immediate: true, flush: "post" },
);
</script>

<template>
  <div v-if="mainMounted" v-show="mainActive" class="flex h-full min-h-0 min-w-0 flex-1 flex-col">
    <Main :open-no="openNo" :view="view" :active="mainActive" />
  </div>
  <KeepAlive :max="5">
    <ThreadPage v-if="!wide && openNo" :key="`${pid}:${openNo}`" :pid="pid" :no="openNo" />
  </KeepAlive>
</template>
