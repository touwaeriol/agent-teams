<script setup lang="ts">
/** 项目指令: the project's `context`, written by the owner and read by every session (like CLAUDE.md). */
import type { ProjectView } from "@/api/views";
import { $t } from "@/i18n";
import { INSTRUCTIONS_MAX } from "@/lib/projectSettings";
import LongTextField from "./LongTextField.vue";
import { useUpdate } from "./useUpdate";

const props = defineProps<{ project: ProjectView }>();
const update = useUpdate(() => props.project.id, $t("项目指令已保存，新开的会话会读到"));
</script>

<template>
  <LongTextField
    id="project-instructions"
    :label="$t('项目指令')"
    :hint="$t('类似 CLAUDE.md：由您编写的指令和规则，统筹、组长和每个成员的每个新会话都会读取并遵循。各仓库的基准分支、分支约定也写在这里。')"
    :placeholder="$t('例如：回答用中文；改完前端要跑 tsc 和 vite build；仓库 org/web 的基准分支：develop。')"
    :value="project.context"
    :max="INSTRUCTIONS_MAX"
    :rows="6"
    :busy="update.isPending.value"
    @save="(context) => update.mutate({ context })"
  />
</template>
