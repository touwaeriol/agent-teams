<script setup lang="ts">
// 目标和名称: goal, name and icon, 项目指令, archive, delete.
import { Archive, ArchiveRestore } from "lucide-vue-next";
import type { ProjectView } from "@/api/views";
import { $t } from "@/i18n";
import DeleteRow from "./DeleteRow.vue";
import Divider from "./Divider.vue";
import GoalField from "./GoalField.vue";
import Heading from "./Heading.vue";
import InstructionsField from "./InstructionsField.vue";
import NameAndIcon from "./NameAndIcon.vue";
import Row from "./Row.vue";
import { useUpdate } from "./useUpdate";

const props = defineProps<{ project: ProjectView }>();
const emit = defineEmits<{ close: [] }>();
const update = useUpdate(() => props.project.id);
</script>

<template>
  <div class="flex flex-col">
    <Heading>{{ $t("目标和名称") }}</Heading>
    <p class="-mt-1 pb-3 text-[13px] leading-5 text-muted-foreground">{{ $t("目标会交给统筹拆里程碑；开着“项目观察员”时，也会定期对照它检查有没有跑偏。") }}</p>
    <GoalField :project="project" />
    <Row :title="$t('名称和图标')"><NameAndIcon :project="project" /></Row>
    <Divider />
    <InstructionsField :project="project" />
    <Divider />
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
