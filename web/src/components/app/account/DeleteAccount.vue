<script setup lang="ts">
// 删除账号 (App Store 5.1.1(v)): a danger row on 外观与账号 opening a password form; on success the session is
// dropped, so App.vue's guard shows the login page.
import { useQueryClient } from "@tanstack/vue-query";
import { ref } from "vue";
import { auth } from "@/api/actions";
import { useAction } from "@/api/mutations";
import { keys } from "@/api/queries";
import DangerZone from "@/components/common/DangerZone.vue";
import Field from "@/components/common/Field.vue";
import FormDialog from "@/components/common/FormDialog.vue";
import { $t } from "@/i18n";

const open = ref(false);
const password = ref("");
const qc = useQueryClient();
const remove = useAction(() => auth.deleteAccount(password.value), {
  success: $t("账号已删除"),
  onSuccess: () => qc.setQueryData(keys.me, null),
});
</script>

<template>
  <DangerZone :title="$t('删除账号')" :description="$t('永久删除这个账号，无法恢复。')" data-delete-account>
    <el-button type="danger" plain @click="(password = ''), (open = true)">{{ $t("删除账号") }}</el-button>
  </DangerZone>
  <FormDialog
    v-model:open="open"
    :title="$t('删除账号')"
    :submit-label="$t('永久删除')"
    :busy="remove.isPending.value"
    :disabled="!password"
    @submit="remove.mutate()"
  >
    <p class="text-[13px] text-destructive">
      {{ $t("删除后无法恢复：你的项目、讨论串和对话、附件和交付物、共享文件、节点和所有登录设备都会一并删除，节点上的守护进程会断开连接。") }}
    </p>
    <Field v-slot="{ id }" :label="$t('输入当前密码确认')">
      <el-input :id="id" v-model="password" type="password" show-password autocomplete="current-password" />
    </Field>
  </FormDialog>
</template>
