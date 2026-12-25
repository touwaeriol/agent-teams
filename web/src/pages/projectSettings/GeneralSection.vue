<script setup lang="ts">
// 目标和名称: 项目目标 (new multiline input replacing 一句话简介), 名称和图标, 项目指令, 归档项目, 删除项目.
import { $t } from "@/i18n";
import { Archive, ArchiveRestore } from "lucide-vue-next";
import { computed, ref, watch } from "vue";
import type { ProjectView } from "@/api/views";
import { planOf } from "@/design/plan";
import DeleteRow from "./DeleteRow.vue";
import Divider from "./Divider.vue";
import Heading from "./Heading.vue";
import InstructionsField from "./InstructionsField.vue";
import NameAndIcon from "./NameAndIcon.vue";
import Row from "./Row.vue";
import { useUpdate } from "./useUpdate";

const props = defineProps<{ project: ProjectView }>();
const emit = defineEmits<{ close: [] }>();
const update = useUpdate(() => props.project.id);

const plan = computed(() => planOf(props.project.id));
const savedGoal = computed(() => plan.value.goal || props.project.description || "");
const goalText = ref(savedGoal.value);
watch(savedGoal, (v) => (goalText.value = v));
const goalDirty = computed(() => goalText.value !== savedGoal.value);

function saveGoal() {
  const trimmed = goalText.value.trim();
  goalText.value = trimmed;
  if (trimmed === savedGoal.value) return;
  plan.value.goal = trimmed;
  update.mutate({ description: trimmed });
}
</script>

<template>
  <div class="flex flex-col">
    <Heading>目标和名称</Heading>
    <p class="-mt-1 pb-3 text-[13px] leading-5 text-muted-foreground">目标会交给统筹拆里程碑，也会交给观察员每天对照检查有没有跑偏。</p>

    <div class="flex flex-col gap-2 pb-3">
      <span class="flex flex-col gap-0.5">
        <label for="project-goal" class="font-medium">项目目标</label>
        <span class="text-[13px] leading-5 text-muted-foreground">写清楚这个项目要做成什么、做到什么程度算完成。</span>
      </span>
      <el-input
        id="project-goal"
        v-model="goalText"
        type="textarea"
        :rows="3"
        class="at-raised"
        placeholder="例如：让团队按席位订阅、自动续费、自助开票；手机上也能随时审批和验收。"
        @blur="goalDirty && saveGoal()"
      />
      <div v-if="goalDirty" class="flex items-center justify-end gap-2">
        <el-button size="small" text @click="goalText = savedGoal">{{ $t("取消") }}</el-button>
        <el-button size="small" type="primary" class="!ml-0" :disabled="update.isPending.value" @click="saveGoal">{{ $t("保存") }}</el-button>
      </div>
    </div>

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
