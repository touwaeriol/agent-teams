<script setup lang="ts">
// 通用: name and icon, intro, models, auto-resume, sub-agents per thread, archive, delete (项目指令 lives in 记忆).
import { $t } from "@/i18n";
import { Archive, ArchiveRestore } from "lucide-vue-next";
import type { ProjectView } from "@/api/views";
import DeleteRow from "./DeleteRow.vue";
import Divider from "./Divider.vue";
import Heading from "./Heading.vue";
import InlineText from "./InlineText.vue";
import ModelFields from "./ModelFields.vue";
import NameAndIcon from "./NameAndIcon.vue";
import Row from "./Row.vue";
import SwitchRow from "./SwitchRow.vue";
import { useUpdate } from "./useUpdate";

const props = defineProps<{ project: ProjectView }>();
const emit = defineEmits<{ close: [] }>();
const update = useUpdate(() => props.project.id);
</script>

<template>
  <div class="flex flex-col">
    <Heading>{{ $t("通用") }}</Heading>
    <Row :title="$t('名称和图标')"><NameAndIcon :project="project" /></Row>
    <Row :title="$t('一句话简介')">
      <InlineText :value="project.description" :placeholder="$t('在项目列表里显示')" :label="$t('一句话简介')" @save="(description: string) => update.mutate({ description })" />
    </Row>
    <ModelFields :project="project" />
    <Divider />
    <SwitchRow
      :title="$t('使用限额重置后自动继续讨论串')"
      :desc="$t('Claude 使用限额用完时，受影响的讨论串会自动暂停；打开后到重置时间自动继续。')"
      :checked="project.auto_resume"
      @change="(v: boolean) => update.mutate({ auto_resume: v })"
    />
    <Row :title="$t('单讨论串子代理上限')" :desc="$t('一个讨论串同时运行的子代理最多几个，多出来的排队（项目总数不超过编制合计）。')">
      <el-input-number
        :model-value="project.agent_runs_per_thread"
        :min="1"
        :max="50"
        size="small"
        :aria-label="$t('单讨论串子代理上限')"
        @change="(v: number | undefined) => v && v !== project.agent_runs_per_thread && update.mutate({ agent_runs_per_thread: v })"
      />
    </Row>
    <Row :title="$t('归档项目')" :desc="project.archived ? $t('已归档：侧栏收在“已归档”里。') : $t('从侧栏收起，随时可以恢复。')">
      <el-button size="small" @click="update.mutate({ archived: !project.archived })">
        <ArchiveRestore v-if="project.archived" /><Archive v-else />
        {{ project.archived ? $t("恢复") : $t("归档") }}
      </el-button>
    </Row>
    <span class="pt-3 text-[13px] text-muted-foreground">{{ $t("危险区域") }}</span>
    <DeleteRow :project="project" @close="emit('close')" />
  </div>
</template>
