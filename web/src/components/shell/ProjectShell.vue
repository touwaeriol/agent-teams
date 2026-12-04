<script setup lang="ts">
/**
 * Project pages: the project sidebar, plus the user's and the project's live event streams. A full-screen page
 * (route meta.full: a deliverable, the office) hides the sidebar. Phones get the tab bar instead (ShellFrame).
 */
import { $t } from "@/i18n";
import { computed, ref, watch } from "vue";
import { useRoute } from "vue-router";
import { usePane } from "@/lib/layout";
import { overviewTabOf, type OverviewTab } from "@/lib/overviewTab";
import OverviewPane from "@/pages/main/OverviewPane.vue";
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
// Medium windows (design #107 §2): inside a project the list column is its overview, not the project list
// (‹ 项目 at its top goes back to that). ?sheet= picks the tab, as it opens the phone's sheet.
const pane = usePane();
const overview = computed(() => (pane.value.pane === "medium" && !full.value ? pid.value : undefined));
const tab = ref<OverviewTab>("threads");
watch(() => route.query.sheet, (s) => (tab.value = overviewTabOf(s) ?? tab.value), { immediate: true });
</script>

<template>
  <ShellFrame>
    <template #nav>
      <aside v-if="overview" :aria-label="$t('项目概览')" class="flex h-full w-[300px] flex-col border-r bg-panel min-[860px]:w-[360px]" data-overview-column>
        <OverviewPane v-model:tab="tab" :pid="overview" variant="pane" />
      </aside>
      <ProjectSidebar v-else-if="!full" :me="me" />
    </template>
  </ShellFrame>
</template>
