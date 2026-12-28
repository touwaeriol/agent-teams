<script setup lang="ts">
import Card from "@/components/app/Card.vue";
import { $t } from "@/i18n";
/** One server: name, user@host:port (via: the jump server's name), auth (its SSH key, or a warning when that key was deleted), pinned host key, password age, projects, the role templates that may reach it; 测试连接 / 编辑 / 访问记录 / 删除. */
import { KeyRound, Lock } from "lucide-vue-next";
import { computed, ref } from "vue";
import { RouterLink } from "vue-router";
import { servers as serverActions } from "@/api/actions";
import { useAction, useOptimisticAction } from "@/api/mutations";
import { keys, useRoles } from "@/api/queries";
import type { ServerTestResult, ServerView } from "@/api/views";
import ServerTestPanel from "@/components/app/servers/ServerTestPanel.vue";
import Callout from "@/components/common/Callout.vue";
import ConfirmAction from "@/components/common/ConfirmAction.vue";
import Spinner from "@/components/common/Spinner.vue";
import { toggleSkill } from "@/lib/roles";
import { grantNotes } from "@/lib/roleRisk";
import { AUTH_LABEL, endpoint, serverRoleOptions } from "@/lib/servers";
import { serverKeyLine } from "@/lib/sshKeys";
import { timeAgo } from "@/lib/utils";
import ServerAudit from "./ServerAudit.vue";

const props = defineProps<{ server: ServerView; via?: string }>();
const emit = defineEmits<{ edit: [] }>();
const result = ref<ServerTestResult | null>(null);
const showAudit = ref(false);
const test = useAction(() => serverActions.test(props.server.id), {
  invalidate: () => [keys.servers, keys.serverAudit(props.server.id)],
  onSuccess: (r) => (result.value = r),
});
const reset = useAction(() => serverActions.resetHostKey(props.server.id), {
  invalidate: [keys.servers],
  success: $t("主机密钥已重置，再测试一次会重新固定"),
  onSuccess: () => (result.value = null),
});
const keyLine = computed(() => serverKeyLine(props.server));
const roles = useRoles();
const roleOptions = computed(() => serverRoleOptions(roles.data.value?.roles ?? [], props.server.roles ?? []));
const notes = computed(() => grantNotes(roles.data.value?.roles ?? [], props.server.roles ?? []));
// Changes the role templates only; projects follow on 更新所有项目的服务器权限. The tick shows at once
// (props.server comes from the cached list), so the next tick builds on it.
const setRoles = useOptimisticAction((list: string[]) => serverActions.setRoles(props.server.id, list), {
  key: () => keys.servers,
  apply: (all: ServerView[], list) => all.map((s) => (s.id === props.server.id ? { ...s, roles: list } : s)),
  invalidate: [keys.roles],
});
const toggleRole = (role: string) => setRoles.mutate(toggleSkill(props.server.roles, role));
const remove = useAction(() => serverActions.remove(props.server.id), { invalidate: [keys.servers], success: $t("服务器已删除") });
</script>

<template>
  <Card as="article" class="gap-3 px-5 py-[18px]" :data-server="server.name">
    <div class="flex flex-wrap items-center justify-between gap-2.5">
      <span class="flex min-w-0 flex-wrap items-center gap-2.5">
        <span class="font-mono text-[17px] font-semibold">{{ server.name }}</span>
        <span class="font-mono text-[13px] text-muted-foreground">{{ endpoint(server) }}</span>
        <span v-if="via" class="text-[13px] text-muted-foreground" data-via>{{ $t("经由 {name}", { name: via }) }}</span>
      </span>
      <span class="flex flex-wrap gap-2 [&>.el-button]:!ml-0">
        <el-button size="small" :disabled="test.isPending.value" @click="test.mutate()"><Spinner v-if="test.isPending.value" /> {{ $t("测试连接") }}</el-button>
        <el-button size="small" @click="emit('edit')">{{ $t("编辑") }}</el-button>
        <el-button size="small" @click="showAudit = !showAudit">{{ showAudit ? $t("收起记录") : $t("访问记录") }}</el-button>
        <ConfirmAction
          :title="$t('删除服务器 {name}？', { name: server.name })"
          :description="$t('会从所有项目里移除，员工的会话立即连不上它；访问记录保留。')"
          size="small"
          @confirm="remove.mutate()"
        >{{ $t("删除") }}</ConfirmAction>
      </span>
    </div>
    <dl class="grid grid-cols-1 gap-x-6 gap-y-1.5 text-[13px] sm:grid-cols-2">
      <div class="flex gap-2">
        <dt class="w-20 shrink-0 text-muted-foreground">{{ $t("认证方式") }}</dt>
        <dd class="flex items-center gap-1.5">
          <KeyRound v-if="server.auth_kind === 'private_key'" class="size-3.5" /><Lock v-else class="size-3.5" />
          {{ AUTH_LABEL[server.auth_kind] }}
        </dd>
      </div>
      <div v-if="server.auth_kind === 'password'" class="flex gap-2">
        <dt class="w-20 shrink-0 text-muted-foreground">{{ $t("凭证更新") }}</dt>
        <dd>{{ timeAgo(server.cred_updated_at) }}</dd>
      </div>
      <div v-if="keyLine" class="flex min-w-0 gap-2 sm:col-span-2" data-server-key>
        <dt class="w-20 shrink-0 text-muted-foreground">{{ $t("SSH 密钥") }}</dt>
        <dd class="flex min-w-0 flex-wrap items-baseline gap-x-2">
          <RouterLink v-if="keyLine.name" :to="{ query: { tab: 'keys' } }" class="font-medium hover:underline">{{ keyLine.name }}</RouterLink>
          <span v-if="keyLine.type" class="text-xs text-muted-foreground">{{ keyLine.type }}</span>
          <span class="break-all font-mono text-xs leading-5">{{ keyLine.fingerprint }}</span>
        </dd>
      </div>
      <div class="flex min-w-0 gap-2 sm:col-span-2">
        <dt class="w-20 shrink-0 text-muted-foreground">{{ $t("主机指纹") }}</dt>
        <dd class="min-w-0">
          <span v-if="server.host_key_fp" class="break-all font-mono text-xs leading-5">{{ server.host_key_fp }}</span>
          <span v-else class="text-warn">{{ $t("还没固定：点“测试连接”，第一次连接时固定") }}</span>
        </dd>
      </div>
      <div class="flex gap-2 sm:col-span-2">
        <dt class="w-20 shrink-0 text-muted-foreground">{{ $t("使用的项目") }}</dt>
        <dd class="text-foreground/85">{{ server.projects?.length ? server.projects.map((p) => p.name).join("、") : $t("还没有项目使用（在“项目设置 → 代码和环境”里选用）") }}</dd>
      </div>
      <div class="flex gap-2 sm:col-span-2" data-server-roles>
        <dt class="w-20 shrink-0 text-muted-foreground">{{ $t("能访问的岗位") }}</dt>
        <dd class="flex flex-col gap-1">
          <span class="flex flex-wrap gap-x-4 gap-y-1">
            <span v-for="o in roleOptions" :key="o.role" :data-role="o.role">
              <el-checkbox :model-value="o.on" @update:model-value="toggleRole(o.role)">{{ o.title }}</el-checkbox>
            </span>
          </span>
          <span v-for="n in notes" :key="n" class="text-xs text-warn" data-grant-note>{{ n }}</span>
        </dd>
      </div>
    </dl>
    <Callout v-if="server.key_missing" tone="bad" data-key-missing>
      <span>{{ $t("密钥已删除，请编辑并选择另一把密钥。在那之前员工连不上这台服务器。") }}</span>
      <el-button link type="primary" class="!ml-2 align-baseline" @click="emit('edit')">{{ $t("去编辑") }}</el-button>
    </Callout>
    <ServerTestPanel v-if="result" :result="result" :resetting="reset.isPending.value" @reset="reset.mutate()" />
    <ServerAudit v-if="showAudit" :server-id="server.id" />
  </Card>
</template>
