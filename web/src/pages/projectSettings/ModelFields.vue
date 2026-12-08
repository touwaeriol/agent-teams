<script setup lang="ts">
import { $t } from "@/i18n";
/**
 * 模型 (#151): the coordinator's agent pick (an agent is required; the same setting the menu under
 * the coordinator's box switches) and new threads' lead pick (自动 = by load over the role's enabled
 * agents, or one agent), each with a model and an effort. Saved on change.
 */
import AgentPicker from "@/components/app/models/AgentPicker.vue";
import type { ProjectView } from "@/api/views";
import { pickValid, type AgentPick, type PickTier } from "@/lib/agentPick";
import Row from "./Row.vue";
import { useUpdate } from "./useUpdate";

const props = defineProps<{ project: ProjectView }>();
const update = useUpdate(() => props.project.id);
const KEYS: Record<PickTier, "coordinator_pick" | "lead_pick"> = { coordinator: "coordinator_pick", lead: "lead_pick" };
const save = (tier: PickTier, pick: AgentPick) => pickValid(pick, tier) && update.mutate({ [KEYS[tier]]: pick });
</script>

<template>
  <div class="flex flex-col pt-3">
    <span class="pb-1">{{ $t("模型") }}</span>
    <span class="text-[13px] text-muted-foreground">
      {{ $t("统筹和讨论串组长各用岗位里的哪个方案、什么模型和思考强度；只列出有可用节点的方案。模型留空用方案默认，也可以直接输入模型 ID。成员和子代理按自己岗位的方案。") }}
    </span>
    <Row :title="$t('统筹')" :desc="$t('立即生效，和统筹输入框下方的切换是同一个设置。')" data-testid="model-row-coordinator">
      <AgentPicker :model-value="project.coordinator_pick" tier="coordinator" :label="$t('统筹方案')" effort @update:model-value="(p: AgentPick) => save('coordinator', p)" />
    </Row>
    <Row :title="$t('讨论串组长')" :desc="$t('新讨论串的默认；已有讨论串在组长输入框下方切换。自动：在岗位启用的方案间按负载分配。')" data-testid="model-row-lead">
      <AgentPicker :model-value="project.lead_pick" tier="lead" :label="$t('讨论串组长方案')" :auto="$t('自动（按负载分配）')" effort @update:model-value="(p: AgentPick) => save('lead', p)" />
    </Row>
  </div>
</template>
