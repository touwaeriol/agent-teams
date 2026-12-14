<script setup lang="ts">
import { $t } from "@/i18n";
/** 重命名 / 删除 for one row or tile. */
import { MoreHorizontal } from "lucide-vue-next";
import { ref } from "vue";
import { deliverables as deliverableActions } from "@/api/actions";
import { useAction } from "@/api/mutations";
import { keys } from "@/api/queries";
import type { DeliverableView } from "@/api/views";
import ConfirmAction from "@/components/common/ConfirmAction.vue";
import DropdownMenu from "@/components/common/DropdownMenu.vue";
import Field from "@/components/common/Field.vue";
import FormDialog from "@/components/common/FormDialog.vue";
import { useMountOnce } from "@/lib/mountOnce";

const props = defineProps<{ pid: string; item: DeliverableView }>();
const renaming = ref(false);
const deleting = ref(false);
const confirming = useMountOnce(() => deleting.value);
const title = ref(props.item.title);
const invalidate = () => [keys.allDeliverables(props.pid)];
const rename = useAction(() => deliverableActions.rename(props.item.id, title.value.trim()), { invalidate, onSuccess: () => (renaming.value = false) });
const remove = useAction(() => deliverableActions.remove(props.item.id), { invalidate, success: $t("已删除") });
function run(command: string) {
  if (command === "rename") {
    title.value = props.item.title;
    renaming.value = true;
  } else if (command === "delete") deleting.value = true;
}
</script>

<template>
  <DropdownMenu placement="bottom-end" @command="run">
    <button
      type="button"
      :aria-label="$t('{title} 的菜单', { title: item.title })"
      class="flex size-7 shrink-0 items-center justify-center rounded-md text-muted-foreground opacity-0 hover:bg-background focus:opacity-100 group-hover:opacity-100 aria-expanded:opacity-100 touch:opacity-100"
    >
      <MoreHorizontal class="size-4" />
    </button>
    <template #menu>
      <el-dropdown-item command="rename">{{ $t("重命名") }}</el-dropdown-item>
      <el-dropdown-item command="delete" class="is-destructive">{{ $t("删除") }}</el-dropdown-item>
    </template>
  </DropdownMenu>
  <FormDialog v-model:open="renaming" :title="$t('重命名')" :submit-label="$t('保存')" :busy="rename.isPending.value" :disabled="!title.trim()" @submit="rename.mutate()">
    <Field v-slot="{ id }" :label="$t('名称')"><el-input :id="id" v-model="title" /></Field>
  </FormDialog>
  <ConfirmAction
    v-if="confirming"
    v-model:open="deleting"
    :title="$t('删除交付物「{title}」？', { title: item.title })"
    :description="$t('删除后全部版本和评论都会移除，不能恢复。')"
    :confirm-label="$t('删除')"
    @confirm="remove.mutate()"
  />
</template>
