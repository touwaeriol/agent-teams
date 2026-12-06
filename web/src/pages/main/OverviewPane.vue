<script setup lang="ts">
// A project's overview (design #107 §2): 讨论串 / 资料库 / 定时任务 under a segmented control, with search for the
// first two. Self-contained (only the project id), so it goes wherever the window puts it: the phone's sheet
// (MobileOverview, `sheet`) or the list column of a medium window (`pane`: with ‹ 项目 above it, ProjectShell gets it from the router).
// Visited tabs stay mounted (useMountOnce + v-show) so their scroll and state survive switching.
import { $t } from "@/i18n";
import { ArrowLeft, ChevronLeft, Search } from "lucide-vue-next";
import { computed, ref } from "vue";
import { RouterLink, useRoute, useRouter } from "vue-router";
import { useMe, useThreads } from "@/api/queries";
import LibraryBrowser from "@/components/app/deliverables/LibraryBrowser.vue";
import SchedulesPanel from "@/components/app/schedules/SchedulesPanel.vue";
import IconButton from "@/components/common/IconButton.vue";
import SegmentedTabs from "@/components/common/SegmentedTabs.vue";
import { useMountOnce } from "@/lib/mountOnce";
import { type OverviewTab } from "@/lib/overviewTab";
import { usePlatform } from "@/lib/platform";
import { listView } from "@/lib/threadListView";
import { cn } from "@/lib/utils";
import { OVERVIEW_TABS, threadPath } from "./logic";
import PanelList from "./PanelList.vue";

const props = withDefaults(defineProps<{ pid: string; variant: "sheet" | "pane"; active?: boolean }>(), { active: true });
const tab = defineModel<OverviewTab>("tab", { required: true });
const router = useRouter();
const route = useRoute();
/** Beside the page (the list column) the open thread is marked; in the phone sheet nothing is open behind it. */
const selected = computed(() => (props.variant === "pane" && route.params.pid === props.pid ? Number(route.params.no) || null : null));
const threads = useThreads(() => props.pid);
const me = useMe();
const android = usePlatform().platform === "android";

const view = computed(() => listView(props.pid));
const librarySearch = ref(false);
const searching = computed(() => (tab.value === "threads" ? view.value.searching : librarySearch.value));
const threadsMounted = useMountOnce(() => tab.value === "threads");
const libraryMounted = useMountOnce(() => tab.value === "library");
const schedulesMounted = useMountOnce(() => tab.value === "schedules");
function toggleSearch() {
  if (tab.value === "library") return void (librarySearch.value = !librarySearch.value);
  view.value.searching = !view.value.searching;
  if (!view.value.searching) view.value.q = "";
}
const open = (no: number) => void router.push(threadPath(props.pid, no));
</script>

<template>
  <div class="flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden" :data-overview="variant">
    <header v-if="variant === 'pane'" class="flex h-14 shrink-0 items-center gap-1 px-2">
      <RouterLink to="/projects" :aria-label="$t('项目')" class="tap-area flex h-10 min-w-10 items-center justify-center text-[17px] text-primary active:opacity-50">
        <ArrowLeft v-if="android" class="size-6" :stroke-width="2" />
        <template v-else>
          <ChevronLeft class="size-7" :stroke-width="2" />
          <span class="-ml-1">{{ $t("项目") }}</span>
        </template>
      </RouterLink>
    </header>
    <div :class="cn('flex shrink-0 items-center gap-2', !android && 'px-4 pb-2')">
      <SegmentedTabs v-model="tab" :items="OVERVIEW_TABS" :aria-label="$t('项目概览')" class="min-w-0 flex-1" />
      <IconButton v-if="tab !== 'schedules'" :label="tab === 'threads' ? $t('搜索讨论串') : $t('搜索资料库')" :active="searching" :class="android ? 'mr-2' : undefined" @click="toggleSearch">
        <Search :stroke-width="1.8" />
      </IconButton>
    </div>
    <div v-if="threadsMounted" v-show="tab === 'threads'" class="flex min-h-0 flex-1 flex-col">
      <PanelList :pid="pid" :threads="threads.data.value ?? []" :loading="threads.isLoading.value" :user-id="me.data.value?.id ?? 'anon'" sheet :selected="selected" :active="active && tab === 'threads'" @open="open" @library="tab = 'library'" />
    </div>
    <LibraryBrowser v-if="libraryMounted" v-show="tab === 'library'" :pid="pid" variant="sheet" :search="librarySearch" :active="active && tab === 'library'" />
    <div v-if="schedulesMounted" v-show="tab === 'schedules'" class="scroll-thin min-h-0 flex-1 overflow-y-auto overflow-x-hidden overscroll-y-contain px-4 pb-6 pt-2">
      <SchedulesPanel :pid="pid" :active="active && tab === 'schedules'" />
    </div>
  </div>
</template>
