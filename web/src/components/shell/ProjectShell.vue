<script setup lang="ts">
/**
 * Project pages: the project sidebar, plus the user's and the project's live event streams. A full-screen page
 * (route meta.full: a deliverable viewer) hides the sidebar. Phones get the tab bar instead (ShellFrame).
 */
import { $t } from "@/i18n";
import { computed, watch, type Component } from "vue";
import { useRoute } from "vue-router";
import { overviewPlace, overviewTabOf, useColumnTab } from "@/lib/overviewTab";
import { useProjectEvents, useUserEvents } from "@/api/sse";
import type { UserView } from "@/api/views";
import ProjectSidebar from "./ProjectSidebar.vue";
import { useNavMode } from "./nav";
import ShellFrame from "./ShellFrame.vue";

/** `overview`: the project's overview for the list column (pages/main/OverviewPane, handed in by the router). */
defineProps<{ me: UserView; overview?: Component }>();
const route = useRoute();
const pid = computed(() => (typeof route.params.pid === "string" ? route.params.pid : undefined));
useUserEvents(true);
useProjectEvents(pid);
const full = computed(() => route.meta.full === true);
// Beside the rail (design #107 §2) the list column inside a project is its overview, not the project list
// (‹ 项目 at its top goes back to that), except on the project's home pages (route meta.home). ?sheet= picks the tab, as it opens the phone's sheet.
const mode = useNavMode();
const column = computed(() => (overviewPlace(mode.value, false) === "column" && !full.value && !route.meta.home ? pid.value : undefined));
const { tab, set: setTab } = useColumnTab();
watch(() => route.query.sheet, (s) => (tab.value = overviewTabOf(s) ?? tab.value), { immediate: true });
</script>

<template>
  <ShellFrame>
    <template #nav>
      <aside v-if="column && overview" :aria-label="$t('项目概览')" class="flex h-full w-[300px] flex-col border-r bg-panel min-[860px]:w-[360px]" data-overview-column>
        <component :is="overview" :tab="tab" @update:tab="setTab" :pid="column" variant="pane" />
      </aside>
      <ProjectSidebar v-else-if="!full" :me="me" />
    </template>
  </ShellFrame>
</template>
