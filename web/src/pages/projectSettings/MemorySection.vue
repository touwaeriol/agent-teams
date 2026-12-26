<script setup lang="ts">
// 记忆: what the employees note down on their own (MEMORY.md + topic files; 项目指令 is under 目标和名称). With the shared folder on
// they are files in the project's .memory/ the employees edit with their own file tools (or the
// memory_* tools). Every new session reads MEMORY.md.
import { $t } from "@/i18n";
import { RouterLink } from "vue-router";
import type { ProjectView } from "@/api/views";
import { sectionLabel, settingsPath } from "@/lib/projectSettings";
import Heading from "./Heading.vue";
import MemoryFileList from "@/components/memory/MemoryFileList.vue";

defineProps<{ project: ProjectView }>();
</script>

<template>
  <div class="flex flex-col">
    <Heading>{{ $t("记忆") }}</Heading>
    <div class="flex flex-col gap-1 pb-2">
      <h3 class="font-medium">{{ $t("自动记忆") }}</h3>
      <p class="text-[13px] leading-5 text-muted-foreground">{{ $t("Claude 在此项目中工作时自行记录的笔记：做过的决定、约定、你的偏好、踩过的坑。每个新会话开始时读取 MEMORY.md，需要时再读各个记忆文件。这些文件放在共享文件夹的 .memory/ 里，员工可以直接修改。") }}</p>
      <p class="text-[13px] leading-5 text-muted-foreground">
        {{ $t("你写的固定规则在") }}
        <RouterLink :to="settingsPath(project.id, 'general')" replace class="text-brand hover:underline">{{ sectionLabel("general") }} → {{ $t("项目指令") }}</RouterLink>{{ $t("；跨项目的偏好在") }}
        <RouterLink to="/settings/memory" class="text-brand hover:underline">{{ $t("设置 → 我的记忆") }}</RouterLink>{{ $t("。") }}
      </p>
    </div>
    <MemoryFileList :key="project.id" :pid="project.id" :label="$t('{name} 项目', { name: project.name })" :heading="$t('阅读所有任务')" />
  </div>
</template>
