<script setup lang="ts">
// 删除账号 (App Store 5.1.1(v)), confirmed twice: ConfirmAction lists what goes, then a password form deletes. On
// success the session is dropped, so App.vue's guard shows the login page.
import { useQueryClient } from "@tanstack/vue-query";
import { nextTick, ref } from "vue";
import { auth } from "@/api/actions";
import { useAction } from "@/api/mutations";
import { keys } from "@/api/queries";
import ConfirmAction from "@/components/common/ConfirmAction.vue";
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
// After the first confirmation has closed (on phones its action sheet must leave before the next sheet opens).
const askPassword = () => {
  password.value = "";
  void nextTick(() => (open.value = true));
};
</script>

<template>
  <DangerZone :title="$t('删除账号')" :description="$t('永久删除这个账号和它名下的全部数据，无法恢复。')" data-delete-account>
    <ConfirmAction
      :title="$t('删除账号？')"
      :description="$t('会永久删除这个账号名下的全部数据：所有项目、讨论串和对话、附件和交付物、节点和环境、共享文件，以及所有登录设备，删除后无法恢复。节点所在机器上的本地文件不在平台上，需要你自己清理。')"
      :confirm-label="$t('继续')"
      @confirm="askPassword"
    >
      {{ $t("删除账号") }}
    </ConfirmAction>
  </DangerZone>
  <FormDialog
    v-model:open="open"
    :title="$t('确认删除账号')"
    :description="$t('输入当前密码，再点「确认删除」，账号和数据会立即删除。')"
    :submit-label="$t('确认删除')"
    :busy="remove.isPending.value"
    :disabled="!password"
    @submit="remove.mutate()"
  >
    <Field v-slot="{ id }" :label="$t('当前密码')">
      <el-input :id="id" v-model="password" type="password" show-password autocomplete="current-password" />
    </Field>
  </FormDialog>
</template>
