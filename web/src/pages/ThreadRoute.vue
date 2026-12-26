<script setup lang="ts">
// The project board's addresses (router.ts `board`): /projects/:pid, /projects/:pid/settings[/:section] and
// /projects/:pid/threads/:no(/:tab). Main with no thread open, or on wide screens with this thread open in the right
// panel (the tab names a view open over the chat); narrower screens get the thread page for a thread.
// One component for all of them, so opening or closing a thread does not remount the board.
import { computed } from "vue";
import { useRoute } from "vue-router";
import { detailViewOf } from "@/components/app/thread/detail";
import { useIsWide } from "@/lib/media";
import { useMountOnce } from "@/lib/mountOnce";
import Main from "./Main.vue";
import ThreadPage from "./ThreadPage.vue";

const route = useRoute();
const wide = useIsWide();
const pid = computed(() => String(route.params.pid ?? ""));
const openNo = computed(() => Number(route.params.no) || null);
const view = computed(() => detailViewOf(route.params.tab));
const mainActive = computed(() => wide.value || !openNo.value);
const mainMounted = useMountOnce(() => mainActive.value);
</script>

<template>
  <div v-if="mainMounted" v-show="mainActive" class="flex h-full min-h-0 min-w-0 flex-1 flex-col overflow-hidden">
    <Main :open-no="openNo" :view="view" :active="mainActive" />
  </div>
  <KeepAlive :max="5">
    <ThreadPage v-if="!wide && openNo" :key="`${pid}:${openNo}`" :pid="pid" :no="openNo" />
  </KeepAlive>
</template>
