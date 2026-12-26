<script setup lang="ts">
// The home's top bar on wider windows: switch project, 首页 / 统筹, then the project's other pages. Phones have the ScrollPage's own bar.
import { $t } from "@/i18n";
import { MoreHorizontal, Pin } from "lucide-vue-next";
import { computed } from "vue";
import { useRouter } from "vue-router";
import type { ProjectView } from "@/api/views";
import IconButton from "@/components/common/IconButton.vue";
import IconMenu from "@/components/common/IconMenu.vue";
import ProjectSwitcher from "@/components/shell/ProjectSwitcher.vue";
import ProjectTabs from "@/components/shell/ProjectTabs.vue";
import { projectPages } from "./pages";

const props = defineProps<{ pid: string; project?: ProjectView }>();
defineEmits<{ pin: [] }>();
const router = useRouter();
const pages = computed(() => projectPages(props.pid));
</script>

<template>
  <header class="flex h-14 shrink-0 items-center justify-between gap-2 border-b bg-background px-2.5 single:hidden page-sm:px-4" data-overview-header>
    <div class="flex min-w-0 items-center gap-1.5">
      <ProjectSwitcher v-if="project" :project="project" />
      <ProjectTabs :pid="pid" current="home" />
    </div>
    <div class="flex shrink-0 items-center gap-0.5">
      <IconButton v-if="project" :label="project.pinned ? $t('取消置顶') : $t('置顶')" :active="project.pinned" :class="project.pinned ? '!text-brand' : ''" @click="$emit('pin')">
        <Pin :class="project.pinned && 'fill-current'" :stroke-width="1.8" />
      </IconButton>
      <IconButton v-for="p in pages" :key="p.to" :label="p.label" :to="p.to" class="hidden page-sm:flex"><component :is="p.icon" :stroke-width="1.8" /></IconButton>
      <IconMenu :label="$t('更多')" class="page-sm:hidden" @command="(to: string) => router.push(to)">
        <MoreHorizontal :stroke-width="1.8" />
        <template #menu>
          <el-dropdown-item v-for="p in pages" :key="p.to" :command="p.to"><component :is="p.icon" /> {{ p.label }}</el-dropdown-item>
        </template>
      </IconMenu>
    </div>
  </header>
</template>
