<script setup lang="ts">
// 模型和并发: coordinator model, lead model, max sub-agents per task/thread, and auto-resume after quota reset.
import { $t } from "@/i18n";
import type { ProjectView } from "@/api/views";
import Divider from "./Divider.vue";
import Heading from "./Heading.vue";
import ModelFields from "./ModelFields.vue";
import Row from "./Row.vue";
import SwitchRow from "./SwitchRow.vue";
import { useUpdate } from "./useUpdate";

const props = defineProps<{ project: ProjectView }>();
const update = useUpdate(() => props.project.id);
</script>

<template>
  <div class="flex flex-col">
    <Heading>模型和并发</Heading>
    <p class="-mt-1 pb-1 text-[13px] leading-5 text-muted-foreground">不改也能正常使用；需要固定特定模型或调并发上限时再调整。</p>
    <ModelFields :project="project" />
    <Divider />
    <Row :title="$t('单讨论串子代理上限')" :desc="$t('每个讨论串同时运行的子代理上限，多出来的排队；总量由节点负载把关。')">
      <el-input-number
        :model-value="project.agent_runs_per_thread"
        :min="1"
        :max="50"
        size="small"
        :aria-label="$t('单讨论串子代理上限')"
        @change="(v: number | undefined) => v && v !== project.agent_runs_per_thread && update.mutate({ agent_runs_per_thread: v })"
      />
    </Row>
    <SwitchRow
      :title="$t('使用限额重置后自动继续讨论串')"
      :desc="$t('Claude 使用限额用完时，受影响的讨论串会自动暂停；打开后到重置时间自动继续。')"
      :checked="project.auto_resume"
      @change="(v: boolean) => update.mutate({ auto_resume: v })"
    />
  </div>
</template>
