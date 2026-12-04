<script setup lang="ts">
/**
 * Project pages: the project sidebar, plus the user's and the project's live event streams. A full-screen page
 * (route meta.full: a deliverable, the office) hides the sidebar. Phones get the tab bar instead (ShellFrame).
 */
import { $t } from "@/i18n";
import { computed, ref, watch, type Component } from "vue";
import { useRoute, useRouter } from "vue-router";
import { overviewPlace, overviewTabOf, type OverviewTab } from "@/lib/overviewTab";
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
// (‹ 项目 at its top goes back to that). ?sheet= picks the tab, as it opens the phone's sheet.
const mode = useNavMode();
const column = computed(() => (overviewPlace(mode.value, false) === "column" && !full.value ? pid.value : undefined));
const tab = ref<OverviewTab>("threads");
watch(() => route.query.sheet, (s) => (tab.value = overviewTabOf(s) ?? tab.value), { immediate: true });
/** A tab picked in the column also moves ?sheet= once it is in the address, so the header's 资料库 button stays in step. */
const router = useRouter();
function setTab(t: OverviewTab) {
  tab.value = t;
  if (overviewTabOf(route.query.sheet) && route.query.sheet !== t) void router.replace({ query: { ...route.query, sheet: t } });
}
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
