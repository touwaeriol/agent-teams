<script setup lang="ts">
import { $t } from "@/i18n";
/** 项目设置 / 置顶 / 重命名 / 归档 / 删除 (projectMenuItems, shared with the phone list). */
import { MoreHorizontal } from "lucide-vue-next";
import { ref } from "vue";
import type { ProjectView } from "@/api/views";
import ConfirmAction from "@/components/common/ConfirmAction.vue";
import DropdownMenu from "@/components/common/DropdownMenu.vue";
import Field from "@/components/common/Field.vue";
import FormDialog from "@/components/common/FormDialog.vue";
import { projectMenuItems, useProjectActions, type ProjectCommand } from "./projectActions";

const props = defineProps<{ project: ProjectView }>();
const renaming = ref(false);
const name = ref(props.project.name);
const deleting = ref(false);
const actions = useProjectActions();
const { update } = actions;
const patch = (body: { pinned?: boolean; archived?: boolean; name?: string }, onSuccess?: () => void) => update.mutate({ id: props.project.id, body }, { onSuccess });

const COMMANDS: Record<ProjectCommand, () => void> = {
  settings: () => actions.openSettings(props.project.id),
  pin: () => patch({ pinned: !props.project.pinned }),
  rename: () => {
    name.value = props.project.name;
    renaming.value = true;
  },
  archive: () => patch({ archived: !props.project.archived }),
  delete: () => (deleting.value = true),
};
const run = (c: string) => COMMANDS[c as ProjectCommand]?.();
const rename = () => patch({ name: name.value.trim() }, () => (renaming.value = false));
</script>

<template>
  <DropdownMenu @command="run">
    <button
      type="button"
      :aria-label="$t('{name} 的菜单', { name: project.name })"
      class="mr-1 hidden size-7 items-center justify-center rounded-md text-muted-foreground hover:bg-background group-hover:flex aria-expanded:flex touch:flex"
    >
      <MoreHorizontal class="size-4" />
    </button>
    <template #menu>
      <el-dropdown-item v-for="i in projectMenuItems(project)" :key="i.key" :command="i.key" :divided="i.danger" :class="i.danger && 'is-destructive'"><component :is="i.icon" /> {{ i.label }}</el-dropdown-item>
    </template>
  </DropdownMenu>
  <FormDialog v-model:open="renaming" :title="$t('重命名项目')" :submit-label="$t('保存')" :busy="update.isPending.value" :disabled="!name.trim()" @submit="rename">
    <Field v-slot="{ id }" :label="$t('项目名称')">
      <el-input :id="id" v-model="name" autofocus />
    </Field>
  </FormDialog>
  <ConfirmAction
    v-model:open="deleting"
    :title="$t('删除项目「{name}」？', { name: project.name })"
    :description="$t('会关闭全部会话，连同讨论串记录一起删掉，不能恢复。')"
    :confirm-label="$t('删除')"
    @confirm="actions.remove.mutate(project.id)"
  />
</template>
