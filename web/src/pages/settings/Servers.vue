<script setup lang="ts">
// 服务器: remote machines employees may reach over SSH through the console (not 节点, which run the
// agents). Configured here once with the role templates that may reach it; projects take them at
// creation and on 更新所有项目的服务器权限, and 项目设置 → 代码和环境 can still change one project.
// A second tab (?tab=keys) holds the SSH keys servers log in with.
import { $t } from "@/i18n";
import { computed, ref } from "vue";
import { useRoute, useRouter } from "vue-router";
import { useServers, useSshKeys } from "@/api/queries";
import type { ServerView } from "@/api/views";
import EmptyState from "@/components/common/EmptyState.vue";
import Loading from "@/components/common/Loading.vue";
import SegmentedTabs from "@/components/common/SegmentedTabs.vue";
import ApplyRoleServers from "@/components/app/servers/ApplyRoleServers.vue";
import ScrollPage from "@/components/shell/ScrollPage.vue";
import { viaName } from "@/lib/servers";
import { serversTab, type ServersTab } from "@/lib/sshKeys";
import ServerCard from "./servers/ServerCard.vue";
import ServerDialog from "./servers/ServerDialog.vue";
import SshKeyDialog from "./servers/SshKeyDialog.vue";
import SshKeyList from "./servers/SshKeyList.vue";

const route = useRoute();
const router = useRouter();
const tab = computed<ServersTab>({
  get: () => serversTab(route.query.tab),
  set: (t) => void router.replace({ query: { ...route.query, tab: t === "keys" ? "keys" : undefined } }),
});

const servers = useServers();
const list = computed(() => servers.data.value ?? []);
const sshKeys = useSshKeys();
const keyList = computed(() => sshKeys.data.value ?? []);
const tabs = computed(() => [
  { id: "servers" as const, label: servers.data.value ? $t("服务器 {n}", { n: list.value.length }) : $t("服务器") },
  { id: "keys" as const, label: sshKeys.data.value ? $t("SSH 密钥 {n}", { n: keyList.value.length }) : $t("SSH 密钥") },
]);

const dialog = ref(false);
const editing = ref<ServerView | null>(null);
function openDialog(s: ServerView | null) {
  editing.value = s;
  dialog.value = true;
}
const addingKey = ref(false);
</script>

<template>
  <ScrollPage :title="$t('服务器')">
  <main class="at-settings px-4 pb-14 pt-4 sm:px-8 sm:pt-8">
    <div class="flex w-full flex-col gap-5">
      <header class="flex flex-wrap items-end justify-between gap-3">
        <div class="flex items-start gap-1">
          <div class="flex flex-col gap-1.5">
            <h1 class="text-2xl font-semibold single:hidden">{{ $t("服务器") }}</h1>
            <p v-if="tab === 'servers'" class="max-w-[640px] text-[13px] leading-[22px] text-muted-foreground">
              {{ $t("员工可以 ssh 上去部署、排查的远程机器。在这里配置一次并勾选能访问的岗位：新项目自动按岗位授权，已有项目点“更新所有项目的服务器权限”同步，也可以在“项目设置 → 代码和环境”里单独调整。员工的会话经主节点登录，节点上拿不到密码或私钥；每次连接和命令都有访问记录。") }}
            </p>
            <p v-else class="max-w-[640px] text-[13px] leading-[22px] text-muted-foreground">
              {{ $t("SSH 密钥加密保存在主节点上，只显示公钥和指纹，私钥不能再查看，也不会交给员工的会话。一把密钥可以给多台服务器用。") }}
            </p>
          </div>
        </div>
        <div v-if="tab === 'servers'" class="flex flex-wrap gap-2">
          <ApplyRoleServers />
          <el-button type="primary" class="!ml-0 h-[38px]" @click="openDialog(null)">{{ $t("添加服务器") }}</el-button>
        </div>
        <el-button v-else type="primary" class="h-[38px]" @click="addingKey = true">{{ $t("新增密钥") }}</el-button>
      </header>
      <SegmentedTabs v-model="tab" :items="tabs" :aria-label="$t('服务器和 SSH 密钥')" class="self-start single:self-stretch" />
      <template v-if="tab === 'servers'">
        <Loading v-if="servers.isLoading.value" />
        <EmptyState v-if="servers.data.value && list.length === 0" :title="$t('还没有服务器')" :description="$t('点“添加服务器”，填主机、用户，选密码或 SSH 密钥，然后测试连接。')" />
        <ServerCard v-for="s in list" :key="s.id" :server="s" :via="viaName(s, list)" @edit="openDialog(s)" />
      </template>
      <template v-else>
        <Loading v-if="sshKeys.isLoading.value" />
        <EmptyState v-if="sshKeys.data.value && keyList.length === 0" :title="$t('还没有 SSH 密钥')" :description="$t('点“新增密钥”上传已有的私钥，或让平台生成一把 Ed25519 密钥。')" />
        <SshKeyList v-else-if="keyList.length" :list="keyList" />
      </template>
    </div>
    <ServerDialog v-model:open="dialog" :server="editing" />
    <SshKeyDialog v-model:open="addingKey" />
  </main>
  </ScrollPage>
</template>
