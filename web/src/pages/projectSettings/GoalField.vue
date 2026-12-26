<script setup lang="ts">
/** 项目目标: what the coordinator splits into milestones and the observer checks against. */
import type { ProjectView } from "@/api/views";
import { $t } from "@/i18n";
import { GOAL_MAX } from "@/lib/projectSettings";
import LongTextField from "./LongTextField.vue";
import { useUpdate } from "./useUpdate";

const props = defineProps<{ project: ProjectView }>();
const update = useUpdate(() => props.project.id, $t("项目目标已保存"));
</script>

<template>
  <LongTextField
    id="project-goal"
    :label="$t('项目目标')"
    :hint="$t('写清楚这个项目要做成什么、做到什么程度算完成。')"
    :placeholder="$t('例如：让团队按席位订阅、自动续费、自助开票；手机上也能随时审批和验收。')"
    :value="project.goal ?? ''"
    :max="GOAL_MAX"
    :rows="3"
    :busy="update.isPending.value"
    @save="(goal) => update.mutate({ goal: goal.trim() })"
  />
</template>
