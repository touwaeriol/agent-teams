<script setup lang="ts">
// 更新所有项目的服务器权限 (团队岗位 and 服务器 pages): every project's servers and grants become what
// the role templates tick, and live sessions get them now. Asks first: project-level edits are replaced.
import { $t } from "@/i18n";
import { useQueryClient } from "@tanstack/vue-query";
import { ref } from "vue";
import { servers as serverActions } from "@/api/actions";
import { useAction } from "@/api/mutations";
import { keys } from "@/api/queries";
import ConfirmAction from "@/components/common/ConfirmAction.vue";
import Spinner from "@/components/common/Spinner.vue";
import { isProjectServersKey } from "@/lib/servers";

defineProps<{ disabled?: boolean }>();
const open = ref(false);
const client = useQueryClient();
const apply = useAction(() => serverActions.applyRoles(), {
  invalidate: [keys.servers],
  success: (r) => $t("已更新 {n} 个项目的服务器权限", { n: r.projects }),
  onSuccess: () => void client.invalidateQueries({ predicate: (q) => isProjectServersKey(q.queryKey) }),
});
</script>

<template>
  <el-button class="!ml-0 h-[38px]" :disabled="disabled || apply.isPending.value" :title="disabled ? $t('先保存岗位，再更新项目') : undefined" @click="open = true">
    <Spinner v-if="apply.isPending.value" /> {{ $t("更新所有项目的服务器权限") }}
  </el-button>
  <ConfirmAction
    v-model:open="open"
    :title="$t('更新所有项目的服务器权限？')"
    :description="$t('每个项目用哪些服务器、授权给哪些岗位，都会改成岗位设置里勾选的样子，项目里单独改过的会被覆盖；正在运行的员工立即生效。之后仍可以在项目设置里单独调整。')"
    :confirm-label="$t('更新')"
    @confirm="apply.mutate()"
  />
</template>
