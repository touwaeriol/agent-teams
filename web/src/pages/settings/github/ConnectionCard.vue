<script setup lang="ts">
// One GitHub connection: who and when, its repositories (most recently used first, four until
// expanded) and which project uses each; disconnect, the CI-permission approval notice, and for a
// PAT connection the warning that sessions receive the PAT itself.
import Card from "@/components/app/Card.vue";
import { $t } from "@/i18n";
import { computed, ref } from "vue";
import { git } from "@/api/actions";
import { useAction } from "@/api/mutations";
import { keys, useRepos } from "@/api/queries";
import type { GitConnectionView } from "@/api/views";
import { isPatConnection, PAT_WARNING, sortRepos } from "@/components/app/repo/repo";
import Callout from "@/components/common/Callout.vue";
import ConfirmAction from "@/components/common/ConfirmAction.vue";
import Loading from "@/components/common/Loading.vue";
import { connectionKind, REPOS_SHOWN, shortDate, usedText } from "./github";

const props = defineProps<{ connection: GitConnectionView }>();
const repos = useRepos(() => props.connection.id);
const all = ref(false);
const remove = useAction(() => git.remove(props.connection.id), { invalidate: [keys.connections, keys.projects], success: $t("已断开") });
const refresh = useAction(() => git.refresh(props.connection.id), { invalidate: [keys.connections], success: $t("已刷新权限") });
const items = computed(() => sortRepos(repos.data.value?.items ?? []));
const shown = computed(() => (all.value ? items.value : items.value.slice(0, REPOS_SHOWN)));
const more = computed(() => (repos.data.value?.next_cursor ? "+" : ""));
const settingsUrl = computed(() => props.connection.installation_settings_url ?? "");
</script>

<template>
  <Card as="article" class="gap-3 px-5 py-[18px]">
    <div class="flex flex-wrap items-center justify-between gap-2.5">
      <span class="flex items-center gap-2.5">
        <span class="flex size-9 items-center justify-center rounded-full bg-raised font-semibold">{{ connection.login.slice(0, 1).toUpperCase() }}</span>
        <span class="flex flex-col">
          <span class="font-semibold">{{ connection.login || connection.name }}</span>
          <span class="text-xs text-muted-foreground">
            {{ $t("{connection} · 授权于 {created_at}", { connection: connectionKind(connection), created_at: shortDate(connection.created_at) }) }}{{ repos.data.value ? $t(" · {itemsCount}{more} 个仓库", { itemsCount: items.length, more }) : "" }}
          </span>
        </span>
      </span>
      <span class="flex gap-2 [&>.el-button]:!ml-0">
        <el-button v-if="settingsUrl" tag="a" :href="settingsUrl" target="_blank" rel="noreferrer" size="small">{{ $t("在 GitHub 上调整仓库") }}</el-button>
        <ConfirmAction
          :title="$t('断开 {login}？', { login: connection.login })"
          :description="$t('用它的项目会暂时失去仓库凭证；之后连上能访问这些仓库的 GitHub 账号或令牌，会自动接回，进行中的讨论串不用重启。要彻底收回授权，请在 GitHub 上卸载 App。')"
          :confirm-label="$t('断开')"
          size="small"
          @confirm="remove.mutate()"
        >
          {{ $t("断开") }}
        </ConfirmAction>
      </span>
    </div>
    <Callout v-if="isPatConnection(connection)" tone="warn" data-pat-warning>{{ PAT_WARNING }}</Callout>
    <Callout v-if="connection.needs_permission_approval" tone="warn">
      {{ $t("App 有新的权限（如读取 CI 检查、Issues、取消和重跑 Actions）等你在 GitHub 上批准，批准前平台看不到 CI 结果，员工也用不了这些权限。") }}
      <a v-if="settingsUrl" :href="settingsUrl" target="_blank" rel="noreferrer">{{ $t("去批准") }}</a>
      <button type="button" class="underline" @click="refresh.mutate()">{{ $t("我已批准，刷新") }}</button>
    </Callout>
    <div class="flex flex-col rounded-[10px] border border-[#EFEDE8]">
      <Loading v-if="repos.isLoading.value" class="py-4" />
      <span v-for="r in shown" :key="r.full_name" class="flex items-center gap-2.5 border-t border-sidebar px-3 py-2.5 text-[13px] first:border-t-0">
        <span class="min-w-0 flex-1 truncate font-mono">{{ r.full_name }}</span>
        <span class="text-xs text-muted-foreground">{{ r.default_branch }}</span>
        <span class="rounded-full bg-raised px-2 py-px text-[11px] text-[#4A4843]">{{ r.private ? $t("私有") : $t("公开") }}</span>
        <span class="min-w-[88px] text-right text-xs text-muted-foreground">{{ usedText(r) }}</span>
      </span>
      <button v-if="items.length > REPOS_SHOWN" type="button" class="border-t border-sidebar px-3 py-2 text-left text-xs text-muted-foreground hover:text-foreground" @click="all = !all">
        {{ all ? $t("收起") : $t("共 {itemsCount}{more} 个仓库，显示最近使用的 {REPOS_SHOWN} 个 · 显示全部", { itemsCount: items.length, more, REPOS_SHOWN }) }}
      </button>
      <span v-if="repos.data.value && items.length === 0" class="px-3 py-2.5 text-[13px] text-muted-foreground">{{ $t("这个连接看不到任何仓库。") }}</span>
    </div>
  </Card>
</template>
