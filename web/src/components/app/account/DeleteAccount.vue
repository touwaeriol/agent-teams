<script setup lang="ts">
// 删除账号 (App Store 5.1.1(v)): the user asks, an admin deletes. Asking is confirmed twice: ConfirmAction lists what
// goes and who handles it, then a password form submits the request. A pending request shows when it was made and can
// be withdrawn.
import { useQueryClient } from "@tanstack/vue-query";
import { nextTick, ref } from "vue";
import { auth } from "@/api/actions";
import { useAction } from "@/api/mutations";
import { keys, useMe } from "@/api/queries";
import type { UserView } from "@/api/views";
import ConfirmAction from "@/components/common/ConfirmAction.vue";
import DangerZone from "@/components/common/DangerZone.vue";
import Field from "@/components/common/Field.vue";
import FormDialog from "@/components/common/FormDialog.vue";
import { $t } from "@/i18n";
import { DELETION_DAYS, pendingNote } from "./deletion";

const me = useMe();
const qc = useQueryClient();
const open = ref(false);
const password = ref("");
const stored = (u: UserView) => qc.setQueryData(keys.me, u);
const submit = useAction(() => auth.requestDeletion(password.value), {
  success: $t("删除申请已提交"),
  onSuccess: (u) => {
    open.value = false;
    stored(u);
  },
});
const withdraw = useAction(() => auth.withdrawDeletion(), { success: $t("删除申请已撤销"), onSuccess: stored });
// After the first confirmation has closed (on phones its action sheet must leave before the next sheet opens).
const askPassword = () => {
  password.value = "";
  void nextTick(() => (open.value = true));
};
</script>

<template>
  <DangerZone v-if="me.data.value?.deletion_requested_at" :title="$t('删除申请已提交，等待处理')" :description="pendingNote(me.data.value.deletion_requested_at)" data-delete-account>
    <el-button :disabled="withdraw.isPending.value" @click="withdraw.mutate()">{{ $t("撤销申请") }}</el-button>
  </DangerZone>
  <DangerZone v-else :title="$t('删除账号')" :description="$t('申请永久删除这个账号和它名下的全部数据，由管理员审核后删除。')" data-delete-account>
    <ConfirmAction
      :title="$t('删除账号？')"
      :description="
        $t('会永久删除这个账号名下的全部数据：所有项目、讨论串和对话、附件和交付物、节点和环境、共享文件，以及所有登录设备，删除后无法恢复。节点所在机器上的本地文件不在平台上，需要你自己清理。提交后由管理员审核，通常 {days} 天内完成删除。', { days: DELETION_DAYS })
      "
      :confirm-label="$t('继续')"
      @confirm="askPassword"
    >
      {{ $t("删除账号") }}
    </ConfirmAction>
  </DangerZone>
  <FormDialog
    v-model:open="open"
    :title="$t('提交删除申请')"
    :description="$t('输入当前密码，再点「提交申请」。审核前你可以随时撤销。')"
    :submit-label="$t('提交申请')"
    :busy="submit.isPending.value"
    :disabled="!password"
    @submit="submit.mutate()"
  >
    <Field v-slot="{ id }" :label="$t('当前密码')">
      <el-input :id="id" v-model="password" type="password" show-password autocomplete="current-password" />
    </Field>
  </FormDialog>
</template>
