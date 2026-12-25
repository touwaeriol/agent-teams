<script setup lang="ts">
// 记忆: 自动记忆 (MEMORY.md + topic files). 项目指令已移入「目标和名称」.
import { $t } from "@/i18n";
import { RouterLink } from "vue-router";
import type { ProjectView } from "@/api/views";
import MemoryFileList from "@/components/memory/MemoryFileList.vue";
import Heading from "./Heading.vue";

defineProps<{ project: ProjectView }>();
const emit = defineEmits<{ jumpGeneral: [] }>();
</script>

<template>
  <div class="flex flex-col">
    <Heading>{{ $t("记忆") }}</Heading>
    <div class="flex flex-col gap-1 pb-2">
      <h3 class="font-medium">{{ $t("自动记忆") }}</h3>
      <p class="text-[13px] leading-5 text-muted-foreground">
        统筹和组长在此项目中工作时自行记录的笔记：做过的决定、约定、你的偏好和踩过的坑。每个新会话开始时读取 MEMORY.md，按需再读各主题文件。
      </p>
      <p class="text-xs leading-5 text-muted-foreground">
        你编写的固定规则在
        <button type="button" class="text-brand hover:underline" @click="emit('jumpGeneral')">目标和名称 → 项目指令</button>
        里修改；跨项目的个人偏好在
        <RouterLink to="/settings/memory" class="text-brand hover:underline">设置 → 我的记忆</RouterLink>。
      </p>
    </div>
    <MemoryFileList :key="project.id" :pid="project.id" :label="$t('{name} 项目', { name: project.name })" :heading="$t('阅读所有讨论串')" />
  </div>
</template>
