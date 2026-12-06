<script setup lang="ts">
// 服务器: remote machines employees may reach over SSH through the console (not 节点, which run the
// agents). Configured here once with the role templates that may reach it; projects take them at
// creation and on 更新所有项目的服务器权限, and 项目设置 → 环境 can still change one project.
import { $t } from "@/i18n";
import { computed, ref } from "vue";
import { useServers } from "@/api/queries";
import type { ServerView } from "@/api/views";
import EmptyState from "@/components/common/EmptyState.vue";
import Loading from "@/components/common/Loading.vue";
import ApplyRoleServers from "@/components/app/servers/ApplyRoleServers.vue";
import ScrollPage from "@/components/shell/ScrollPage.vue";
import ServerCard from "./servers/ServerCard.vue";
import ServerDialog from "./servers/ServerDialog.vue";

const servers = useServers();
const list = computed(() => servers.data.value ?? []);
const dialog = ref(false);
const editing = ref<ServerView | null>(null);
function openDialog(s: ServerView | null) {
  editing.value = s;
  dialog.value = true;
}
</script>

<template>
  <ScrollPage :title="$t('服务器')">
  <main class="at-settings px-4 pb-14 pt-4 sm:px-8 sm:pt-8">
    <div class="flex w-full flex-col gap-5">
      <header class="flex flex-wrap items-end justify-between gap-3">
        <div class="flex items-start gap-1">
          <div class="flex flex-col gap-1.5">
            <h1 class="text-2xl font-semibold single:hidden">{{ $t("服务器") }}</h1>
            <p class="max-w-[640px] text-[13px] leading-[22px] text-muted-foreground">
              {{ $t("员工可以 ssh 上去部署、排查的远程机器。在这里配置一次并勾选能访问的岗位：新项目自动按岗位授权，已有项目点“更新所有项目的服务器权限”同步，也可以在项目设置 → 环境里单独调整。员工的会话经主节点登录，节点上拿不到密码或私钥；每次连接和命令都有访问记录。") }}
            </p>
          </div>
        </div>
        <div class="flex flex-wrap gap-2">
          <ApplyRoleServers />
          <el-button type="primary" class="!ml-0 h-[38px]" @click="openDialog(null)">{{ $t("添加服务器") }}</el-button>
        </div>
      </header>
      <Loading v-if="servers.isLoading.value" />
      <EmptyState v-if="servers.data.value && list.length === 0" :title="$t('还没有服务器')" :description="$t('点“添加服务器”，填主机、用户和密码或私钥，然后测试连接。')" />
      <ServerCard v-for="s in list" :key="s.id" :server="s" @edit="openDialog(s)" />
    </div>
    <ServerDialog v-model:open="dialog" :server="editing" />
  </main>
  </ScrollPage>
</template>
