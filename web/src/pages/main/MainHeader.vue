<script setup lang="ts">
// The project header from md up: project switcher, coordinator state, 等你 N, then the icons
// 资料库 / 任务 panel / 办公室 and the ⋯ menu (项目首页, 定时任务, 设置); below lg the list column (beside the rail) holds
// the overview. In the shell's one column (phones, short landscape windows: useSingleColumn) it is the three-part bar
// instead: back · the project capsule (switch project) · the overview button with what waits on the user (#81 K4).
import { $t } from "@/i18n";
import { Clock, Home, Library, MoreHorizontal, PanelRight, Settings, Users } from "lucide-vue-next";
import { computed } from "vue";
import { RouterLink, useRouter } from "vue-router";
import type { CoordinatorView, ProjectView, ThreadView } from "@/api/views";
import Dot from "@/components/app/Dot.vue";
import IconButton from "@/components/common/IconButton.vue";
import IconMenu from "@/components/common/IconMenu.vue";
import OutlineButton from "@/components/app/outline/OutlineButton.vue";
import { useProjectWaitingItems, waitingItemUrl } from "@/components/app/cards/waiting";
import NavBar from "@/components/shell/NavBar.vue";
import OverviewButton from "@/components/shell/OverviewButton.vue";
import ProjectSwitcher from "@/components/shell/ProjectSwitcher.vue";
import ProjectTabs from "@/components/shell/ProjectTabs.vue";
import { useSingleColumn } from "@/components/shell/nav";
import { useColumnTab, type OverviewPlace } from "@/lib/overviewTab";
import { coordinatorState, type SidePanel } from "./logic";
import MilestonePill from "./MilestonePill.vue";

/** `place`: where the project overview is (Main): the 任务 panel toggle only exists beside the desktop panel, and with the
 * overview in the list column 资料库 is that column's tab (`library`) instead of a panel over the chat. */
const props = defineProps<{ project: ProjectView; coordinator?: CoordinatorView; threads: ThreadView[]; panel: SidePanel; place: OverviewPlace }>();
const emit = defineEmits<{ panel: [panel: SidePanel]; schedules: []; overview: []; library: []; threads: [] }>();
const router = useRouter();
const columnTab = useColumnTab().tab;
const phone = useSingleColumn();
const column = computed(() => props.place === "column");
const libraryOpen = computed(() => (column.value ? columnTab.value === "library" : props.panel === "library"));
const toggleLibrary = () => (column.value ? emit("library") : emit("panel", props.panel === "library" ? "none" : "library"));
const state = computed(() => coordinatorState(props.coordinator));
/** Everything in the project that waits on the user, from the single server waiting list. */
const { items: waiting } = useProjectWaitingItems(() => props.project.id);
const waitingLink = computed(() => (waiting.value[0] ? waitingItemUrl(waiting.value[0]) : `/projects/${props.project.id}`));
const repos = computed(() => props.project.repos?.map((r) => r.repo).join(" · "));

const COMMANDS: Record<string, () => void> = {
  home: () => void router.push(`/projects/${props.project.id}/overview`),
  schedules: () => emit("schedules"),
  settings: () => void router.push(`/projects/${props.project.id}/settings`),
};
</script>

<template>
  <NavBar v-if="phone">
    <!-- One row on phones: the project shrinks to its icon (and drops its arrow when translations or 10/12 milestones need the room) beside 首页 / 统筹. -->
    <div class="flex min-w-0 items-center gap-1.5 [&_[data-project-capsule]>.truncate]:hidden [&_[data-project-capsule]]:shrink-0 [&_[data-project-capsule]]:pr-2">
      <span class="at-cap-slot flex w-[68px] min-w-10 shrink-[999] justify-end"><ProjectSwitcher :project="project" /></span>
      <ProjectTabs :pid="project.id" current="chat" />
    </div>
    <template #right><OverviewButton :pid="project.id" @click="emit('overview')"><MilestonePill :pid="project.id" /></OverviewButton></template>
  </NavBar>
  <header v-else class="flex h-14 shrink-0 items-center justify-between gap-2 border-b bg-background px-2 page-sm:px-4" data-desktop-header>
    <div class="flex min-w-0 items-center gap-1">
      <ProjectSwitcher :project="project" />
      <ProjectTabs :pid="project.id" current="chat" class="ml-1.5" />
      <span :class="['ml-2.5 hidden items-center gap-1.5 whitespace-nowrap text-xs text-muted-foreground', panel === 'library' ? '' : 'xl:flex']" :title="repos">
        <Dot :color="state.tone" />
        {{ state.text }}
      </span>
    </div>
    <span class="flex shrink-0 items-center gap-0.5">
      <OutlineButton :cid="coordinator?.conversation_id" />
      <RouterLink
        v-if="place !== 'panel' && waiting.length > 0"
        :to="waitingLink"
        class="mr-1.5 flex h-8 items-center rounded-full bg-warn/10 px-2.5 text-xs text-warn"
      >
        {{ $t("等你 {count}", { count: waiting.length }) }}
      </RouterLink>
      <IconButton :label="$t('资料库')" :active="libraryOpen" @click="toggleLibrary">
        <Library :stroke-width="1.8" />
      </IconButton>
      <IconButton
        v-if="place === 'panel'"
        :label="panel === 'threads' ? $t('收起任务面板') : $t('显示任务面板')"
        :active="panel === 'threads'"
        @click="emit('threads')"
      >
        <PanelRight :stroke-width="1.8" />
      </IconButton>
      <IconButton :label="$t('办公室')" :to="`/projects/${project.id}/office`" class="hidden page-sm:flex"><Users :stroke-width="1.8" /></IconButton>
      <IconMenu :label="$t('更多')" @command="(c: string) => COMMANDS[c]?.()">
        <MoreHorizontal :stroke-width="1.8" />
        <template #menu>
          <el-dropdown-item command="home"><Home /> {{ $t("项目首页") }}</el-dropdown-item>
          <el-dropdown-item command="schedules"><Clock /> {{ $t("定时任务") }}</el-dropdown-item>
          <el-dropdown-item command="settings" divided><Settings /> {{ $t("设置") }}</el-dropdown-item>
        </template>
      </IconMenu>
    </span>
  </header>
</template>

<style scoped>
.at-cap-slot {
  container: cap / inline-size;
}
@container cap (max-width: 67px) {
  .at-cap-slot :deep([data-project-capsule]) {
    width: 2.5rem;
    padding-inline: 5px;
  }
  .at-cap-slot :deep([data-project-capsule] > svg) {
    display: none;
  }
}
@supports not (container-type: inline-size) {
  @media (max-width: 390px) {
    .at-cap-slot :deep([data-project-capsule]) {
      width: 2.5rem;
      padding-inline: 5px;
    }
    .at-cap-slot :deep([data-project-capsule] > svg) {
      display: none;
    }
  }
}
</style>
