<script setup lang="ts">
import { $t } from "@/i18n";
/** The phone header's centre on a project page: its icon and name in a capsule, leading to the project overview (#81 D1). */
import { RouterLink } from "vue-router";
import type { ProjectView } from "@/api/views";
import ProjectIcon from "@/components/app/ProjectIcon.vue";

defineProps<{ project: ProjectView }>();
</script>

<template>
  <RouterLink
    :to="`/projects/${project.id}/overview`"
    :aria-label="$t('{name} 项目首页', { name: project.name })"
    class="flex h-10 min-w-0 max-w-full items-center gap-2 rounded-full border border-[#E7E5E0] bg-panel pl-1.5 pr-3.5 shadow-[0_1px_2px_rgba(0,0,0,0.05)] dark:border-border"
    data-project-badge
  >
    <ProjectIcon :project="project" :size="28" />
    <span class="truncate text-[14px] font-semibold">{{ project.name }}</span>
  </RouterLink>
</template>
