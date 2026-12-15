<script setup lang="ts">
import { $t } from "@/i18n";
/** The SSH key list: name, type, fingerprint, public key (copy), the servers using it, when it was added;
 * 重命名 and 删除 (allowed while in use: those servers then need another key). A table on wider
 * windows, cards on phones. Private keys are never here. */
import { computed, ref } from "vue";
import { sshKeys } from "@/api/actions";
import { useAction } from "@/api/mutations";
import { keys } from "@/api/queries";
import type { SshKeyView } from "@/api/views";
import Card from "@/components/app/Card.vue";
import ConfirmAction from "@/components/common/ConfirmAction.vue";
import DataTable, { type Column } from "@/components/common/DataTable.vue";
import Field from "@/components/common/Field.vue";
import FormDialog from "@/components/common/FormDialog.vue";
import { useCopy } from "@/lib/copy";
import { usePane } from "@/lib/layout";
import { deleteKeyText, KEY_NAME_MAX, keyType, usedByText } from "@/lib/sshKeys";
import { timeAgo } from "@/lib/utils";

defineProps<{ list: SshKeyView[] }>();
const pane = usePane();
const compact = computed(() => pane.value.pane === "compact");
const COLUMNS: Column[] = [
  { key: "name", header: $t("名称") },
  { key: "type", header: $t("类型"), class: "whitespace-nowrap" },
  { key: "fingerprint", header: $t("指纹") },
  { key: "public_key", header: $t("公钥") },
  { key: "used_by", header: $t("使用的服务器") },
  { key: "created_at", header: $t("添加时间"), class: "whitespace-nowrap" },
  { key: "actions", header: "", class: "text-right whitespace-nowrap" },
];
const { copy } = useCopy();
const refresh = [keys.sshKeys, keys.servers];
const remove = useAction((id: string) => sshKeys.remove(id), { invalidate: refresh, success: $t("密钥已删除") });

const renaming = ref<SshKeyView | null>(null);
const renameOpen = ref(false);
const newName = ref("");
function startRename(k: SshKeyView) {
  renaming.value = k;
  newName.value = k.name;
  renameOpen.value = true;
}
const rename = useAction(() => sshKeys.rename(renaming.value!.id, newName.value.trim()), {
  invalidate: refresh,
  success: $t("已改名"),
  onSuccess: () => (renameOpen.value = false),
});
const renameSubmit = () => newName.value.trim() && rename.mutate();
</script>

<template>
  <div v-if="compact" class="flex flex-col gap-3">
    <Card v-for="k in list" :key="k.id" as="article" class="gap-1.5 px-4 py-3.5 text-[13px]" :data-ssh-key="k.name">
      <span class="flex flex-wrap items-center gap-2">
        <span class="font-medium">{{ k.name }}</span>
        <span v-if="k.generated" class="text-xs text-muted-foreground">{{ $t("平台生成") }}</span>
      </span>
      <span class="break-all font-mono text-xs text-muted-foreground">{{ keyType(k) }} · {{ k.fingerprint }}</span>
      <span class="text-xs text-muted-foreground">{{ usedByText(k) }} · {{ timeAgo(k.created_at) }}</span>
      <span class="mt-1 flex flex-wrap gap-2 [&>.el-button]:!ml-0">
        <el-button size="small" @click="copy(k.public_key)">{{ $t("复制公钥") }}</el-button>
        <el-button size="small" @click="startRename(k)">{{ $t("重命名") }}</el-button>
        <ConfirmAction :title="$t('删除密钥 {name}？', { name: k.name })" :description="deleteKeyText(k)" size="small" @confirm="remove.mutate(k.id)">{{ $t("删除") }}</ConfirmAction>
      </span>
    </Card>
  </div>
  <DataTable v-else :columns="COLUMNS" :rows="list" :row-key="(k) => k.id" :min-width="860" class="bg-panel">
    <template #cell-name="{ row }">
      <span class="flex flex-col" :data-ssh-key="row.name">
        <span class="font-medium">{{ row.name }}</span>
        <span v-if="row.generated || row.has_passphrase" class="text-xs text-muted-foreground">{{ row.generated ? $t("平台生成") : $t("上传 · 有口令") }}</span>
      </span>
    </template>
    <template #cell-type="{ row }">{{ keyType(row) }}</template>
    <template #cell-fingerprint="{ row }">
      <span class="block max-w-[200px] truncate font-mono text-xs" :title="row.fingerprint">{{ row.fingerprint }}</span>
    </template>
    <template #cell-public_key="{ row }">
      <span class="flex items-center gap-1">
        <span class="max-w-[160px] truncate font-mono text-xs text-muted-foreground" :title="row.public_key">{{ row.public_key }}</span>
        <el-button size="small" text :aria-label="$t('复制公钥')" @click="copy(row.public_key)">{{ $t("复制") }}</el-button>
      </span>
    </template>
    <template #cell-used_by="{ row }">
      <span :class="row.used_by.length ? '' : 'text-muted-foreground'">{{ usedByText(row) }}</span>
    </template>
    <template #cell-created_at="{ row }">{{ timeAgo(row.created_at) }}</template>
    <template #cell-actions="{ row }">
      <span class="inline-flex gap-2 [&>.el-button]:!ml-0">
        <el-button size="small" text @click="startRename(row)">{{ $t("重命名") }}</el-button>
        <ConfirmAction :title="$t('删除密钥 {name}？', { name: row.name })" :description="deleteKeyText(row)" size="small" @confirm="remove.mutate(row.id)">{{ $t("删除") }}</ConfirmAction>
      </span>
    </template>
  </DataTable>
  <FormDialog
    v-model:open="renameOpen"
    :title="$t('重命名密钥 {name}', { name: renaming?.name ?? '' })"
    :submit-label="$t('保存')"
    :busy="rename.isPending.value"
    :disabled="!newName.trim()"
    @submit="renameSubmit"
  >
    <Field v-slot="{ id }" :label="$t('新名称')">
      <el-input :id="id" v-model="newName" :maxlength="KEY_NAME_MAX" />
    </Field>
  </FormDialog>
</template>
