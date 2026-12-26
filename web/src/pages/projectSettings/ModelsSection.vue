<script setup lang="ts">
// 模型和并发: the coordinator's and new leads' models, sub-agents at once per task, going on after a usage limit resets.
import type { ProjectView } from "@/api/views";
import { $t } from "@/i18n";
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
    <Heading>{{ $t("模型和并发") }}</Heading>
    <p class="-mt-1 pb-1 text-[13px] leading-5 text-muted-foreground">{{ $t("不改也能正常使用；需要固定模型或调并发上限时再改。") }}</p>
    <ModelFields :project="project" />
    <Divider />
    <Row :title="$t('单任务子代理上限')" :desc="$t('每个任务同时运行的子代理上限，多出来的排队；总量由节点负载把关。')">
      <el-input-number
        :model-value="project.agent_runs_per_thread"
        :min="1"
        :max="50"
        size="small"
        :aria-label="$t('单任务子代理上限')"
        @change="(v: number | undefined) => v && v !== project.agent_runs_per_thread && update.mutate({ agent_runs_per_thread: v })"
      />
    </Row>
    <SwitchRow
      :title="$t('使用限额重置后自动继续任务')"
      :desc="$t('Claude 使用限额用完时，受影响的任务会自动暂停；打开后到重置时间自动继续。')"
      :checked="project.auto_resume"
      @change="(v: boolean) => update.mutate({ auto_resume: v })"
    />
  </div>
</template>
