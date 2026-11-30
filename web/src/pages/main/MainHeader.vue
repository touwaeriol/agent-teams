<script setup lang="ts">
// The project header from md up: project switcher, coordinator state, 等你 N, then the icons
// 资料库 / 讨论串 panel / 办公室 and the ⋯ menu (项目首页, 定时任务, 设置); narrow screens get 项目概览
// (讨论串 / 资料库 / 定时任务) instead of the panel toggle. Phones get the three-part bar instead:
// ☰ · the project (to its overview) · the overview button with what waits on the user (#81 K4).
import { $t } from "@/i18n";
import { Clock, Home, LayoutList, Library, MoreHorizontal, PanelRight, Settings, Users } from "lucide-vue-next";
import { computed } from "vue";
import { RouterLink, useRouter } from "vue-router";
import type { CoordinatorView, ProjectView, ThreadView } from "@/api/views";
import Dot from "@/components/app/Dot.vue";
import IconButton from "@/components/common/IconButton.vue";
import IconMenu from "@/components/common/IconMenu.vue";
import OutlineButton from "@/components/app/outline/OutlineButton.vue";
import MobileTopBar from "@/components/shell/MobileTopBar.vue";
import OverviewButton from "@/components/shell/OverviewButton.vue";
import ProjectBadge from "@/components/shell/ProjectBadge.vue";
import ProjectSwitcher from "@/components/shell/ProjectSwitcher.vue";
import { useIsMobile } from "@/lib/media";
import { coordinatorState, waitingSummary, type SidePanel } from "./logic";

const props = defineProps<{ project: ProjectView; coordinator?: CoordinatorView; threads: ThreadView[]; panel: SidePanel }>();
const emit = defineEmits<{ panel: [panel: SidePanel]; schedules: []; overview: [] }>();
const router = useRouter();
const phone = useIsMobile();
const state = computed(() => coordinatorState(props.coordinator));
const waiting = computed(() => waitingSummary(props.threads));
const repos = computed(() => props.project.repos?.map((r) => r.repo).join(" · "));

const COMMANDS: Record<string, () => void> = {
  home: () => void router.push(`/projects/${props.project.id}/overview`),
  schedules: () => emit("schedules"),
  settings: () => void router.push(`/projects/${props.project.id}/settings`),
};
</script>

<template>
  <MobileTopBar v-if="phone">
    <ProjectBadge :project="project" />
    <template #right><OverviewButton :pid="project.id" @click="emit('overview')" /></template>
  </MobileTopBar>
  <header v-else class="flex h-14 shrink-0 items-center justify-between gap-2 border-b bg-background px-2 sm:px-4" data-desktop-header>
    <div class="flex min-w-0 items-center gap-1">
      <ProjectSwitcher :project="project" />
      <span :class="['ml-1 hidden items-center gap-1.5 whitespace-nowrap text-xs text-muted-foreground', panel === 'library' ? '' : 'xl:flex']" :title="repos">
        <Dot :color="state.tone" />
        {{ state.text }}
      </span>
    </div>
    <span class="flex shrink-0 items-center gap-0.5">
      <OutlineButton :cid="coordinator?.conversation_id" />
      <RouterLink
        v-if="waiting.count > 0 && waiting.first"
        :to="`/projects/${project.id}/threads/${waiting.first.no}`"
        class="mr-1.5 flex h-8 items-center rounded-full bg-[#FFF4EC] px-2.5 text-xs text-[#B4530B] lg:hidden"
      >
        {{ $t("等你 {count}", { count: waiting.count }) }}
      </RouterLink>
      <IconButton :label="$t('项目概览')" class="lg:hidden" @click="emit('overview')"><LayoutList :stroke-width="1.8" /></IconButton>
      <IconButton :label="$t('资料库')" :active="panel === 'library'" @click="emit('panel', panel === 'library' ? 'threads' : 'library')">
        <Library :stroke-width="1.8" />
      </IconButton>
      <IconButton
        :label="panel === 'threads' ? $t('收起讨论串') : $t('显示讨论串')"
        :active="panel === 'threads'"
        class="max-lg:hidden"
        @click="emit('panel', panel === 'threads' ? 'none' : 'threads')"
      >
        <PanelRight :stroke-width="1.8" />
      </IconButton>
      <IconButton :label="$t('办公室')" :to="`/projects/${project.id}/office`" class="max-sm:hidden"><Users :stroke-width="1.8" /></IconButton>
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
