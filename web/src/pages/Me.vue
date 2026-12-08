<script setup lang="ts">
// /me (我的, phones' third tab): the account, shortcuts to the settings that live on the server, and
// inside a client the settings that live on this device (server, updates). Signing out ends here.
// In the one-column layout it is a grouped list (#107 design: GroupedList / ListRow) of every settings page, and the
// admin pages for admins, each pushed as a page of its own; wider windows keep the short cards. In a browser it
// offers 下载客户端 (the GitHub release), never inside a client.
import { $t } from "@/i18n";
import { useQueryClient } from "@tanstack/vue-query";
import { ChevronRight, ExternalLink } from "lucide-vue-next";
import { computed } from "vue";
import { RouterLink } from "vue-router";
import { auth } from "@/api/actions";
import { useAction } from "@/api/mutations";
import { keys, useMe, useNodes } from "@/api/queries";
import Initial from "@/components/app/Initial.vue";
import GroupedList from "@/components/common/GroupedList.vue";
import ListRow from "@/components/common/ListRow.vue";
import LanguageMenu from "@/components/app/language/LanguageMenu.vue";
import SwitchServerButton from "@/components/app/shell/SwitchServerButton.vue";
import ScrollPage from "@/components/shell/ScrollPage.vue";
import { useNavMode } from "@/components/shell/nav";
import { settingsGroups, TILE } from "@/components/shell/settingsPages";
import { summarizeNodes } from "@/components/shell/nodes";
import { CLIENT_DOWNLOAD_URL, currentClient, currentServerHost, offersClientDownload, privacyPolicyUrl } from "@/lib/clientShell";
import { usePlatform } from "@/lib/platform";

const me = useMe();
const nodes = useNodes();
const client = currentClient();
const download = offersClientDownload(usePlatform().shell);
const openDownload = () => window.open(CLIENT_DOWNLOAD_URL, "_blank", "noopener");
const host = currentServerHost();
const privacyUrl = privacyPolicyUrl();
const user = computed(() => me.data.value);
const name = computed(() => user.value?.display_name || user.value?.email.split("@")[0] || "");
const nodeText = computed(() => {
  const s = summarizeNodes(nodes.data.value ?? []);
  return s.total === 0 ? $t("还没有节点") : $t("{online} / {total} 在线", { online: s.online, total: s.total });
});
const ACCOUNT = computed(() => [
  { to: "/settings/nodes", label: $t("节点"), value: nodeText.value },
  { to: "/settings/team", label: $t("团队与岗位"), value: "" },
  { to: "/settings/appearance", label: $t("外观与语言"), value: "" },
  { to: "/settings/notifications", label: $t("通知"), value: "" },
  { to: "/settings/team", label: $t("全部设置"), value: "" },
]);
// The one-column layout has no settings sidebar: every settings (and, for admins, admin) page is listed here, from the
// same definition as SettingsNav. Wider windows keep the short account list.
const mode = useNavMode();
const single = computed(() => !mode.value.list);
const groups = computed(() => settingsGroups(user.value?.role === "admin"));
const valueOf = (to: string) => (to === "/settings/nodes" ? nodeText.value : undefined);
const qc = useQueryClient();
const logout = useAction(() => auth.logout(), { onSuccess: () => qc.setQueryData(keys.me, null) });
</script>

<template>
  <ScrollPage :title="$t('我的')" large>
    <main class="px-4 pb-24 pt-4 single:pt-0 sm:px-8 sm:pt-10">
      <div v-if="user && single" class="-mx-4 flex flex-col pt-2" data-me-list>
        <GroupedList>
          <ListRow static :title="name" :subtitle="`${user.role === 'admin' ? $t('管理员') : $t('成员')} · ${user.email}`" :inset="76">
            <template #leading><Initial :name="name" bg="#F4E3D7" fg="#A24E1E" :size="48" round /></template>
            <template #trailing><SwitchServerButton /><LanguageMenu /></template>
          </ListRow>
        </GroupedList>
        <GroupedList v-for="g in groups" :key="g.title" :header="g.title" :data-me-section="g.title">
          <ListRow v-for="i in g.items" :key="i.to" :to="i.to" :title="i.label" :value="valueOf(i.to)" :inset="60">
            <template #leading>
              <span class="at-icon-tile flex size-8 shrink-0 items-center justify-center text-white" :style="{ background: i.tile ?? TILE }"><component :is="i.icon" class="size-[18px]" :stroke-width="2" /></span>
            </template>
          </ListRow>
        </GroupedList>
        <GroupedList v-if="client" :header="$t('客户端（只存在这台设备上）')" :footer="$t('界面随客户端一起发布，更新客户端即可用上新界面。')">
          <ListRow :title="$t('服务器')" :value="host" chevron @click="client.switchServer()" />
          <ListRow :title="$t('更新与版本')" chevron @click="client.openSettings()" />
          <ListRow :href="privacyUrl" :title="$t('隐私政策')" />
        </GroupedList>
        <GroupedList v-else>
          <ListRow :href="privacyUrl" :title="$t('隐私政策')" />
        </GroupedList>
        <GroupedList v-if="download" :footer="$t('Mac、Windows、安卓的安装包在 GitHub 发布页；iOS 见 App Store / TestFlight。')">
          <ListRow :title="$t('下载客户端')" chevron @click="openDownload" />
        </GroupedList>
        <GroupedList>
          <ListRow :title="$t('退出登录')" center danger @click="!logout.isPending.value && logout.mutate()" />
        </GroupedList>
      </div>
      <div v-else-if="user" class="mx-auto flex max-w-[560px] flex-col">
        <div class="flex items-center gap-2 single:hidden">
          <h1 class="flex-1 text-2xl font-semibold">{{ $t("我的") }}</h1>
        </div>
        <div class="mt-3.5 flex items-center gap-3 rounded-2xl border bg-panel p-3.5">
          <Initial :name="name" bg="#F4E3D7" fg="#A24E1E" :size="48" round />
          <span class="flex min-w-0 flex-1 flex-col">
            <b class="truncate text-base">{{ name }}</b>
            <span class="truncate text-[13px] text-muted-foreground">{{ user.role === "admin" ? $t("管理员") : $t("成员") }} · {{ user.email }}</span>
          </span>
          <SwitchServerButton />
          <LanguageMenu />
        </div>

        <h2 class="mx-1 mb-2 mt-5 text-[13px] font-semibold text-muted-foreground">{{ $t("账号（服务器上的设置，网页版相同）") }}</h2>
        <div class="overflow-hidden rounded-2xl border bg-panel" :data-me-section="$t('账号（服务器上的设置，网页版相同）')">
          <RouterLink v-for="row in ACCOUNT" :key="row.label" :to="row.to" class="flex h-[50px] items-center justify-between gap-3 border-b border-[#F0EEE9] px-3.5 text-[15px] last:border-b-0">
            <span>{{ row.label }}</span>
            <span class="flex items-center gap-1 text-sm text-muted-foreground">{{ row.value }}<ChevronRight class="size-4" :stroke-width="1.8" /></span>
          </RouterLink>
        </div>

        <template v-if="client">
          <h2 class="mx-1 mb-2 mt-5 text-[13px] font-semibold text-muted-foreground">{{ $t("客户端（只存在这台设备上）") }}</h2>
          <div class="overflow-hidden rounded-2xl border bg-panel">
            <button type="button" class="flex min-h-[56px] w-full items-center justify-between gap-3 border-b border-[#F0EEE9] px-3.5 text-left text-[15px]" @click="client.switchServer()">
              <span class="shrink-0">{{ $t("服务器") }}</span>
              <span class="min-w-0 truncate text-right text-[13px] leading-[17px] text-muted-foreground">{{ host }}<br /><span class="text-[#2F6FEB]">{{ $t("更换") }} ›</span></span>
            </button>
            <button type="button" class="flex h-[50px] w-full items-center justify-between gap-3 border-b border-[#F0EEE9] px-3.5 text-left text-[15px]" @click="client.openSettings()">
              <span>{{ $t("更新与版本") }}</span>
              <ChevronRight class="size-4 text-muted-foreground" :stroke-width="1.8" />
            </button>
            <a :href="privacyUrl" target="_blank" rel="noopener noreferrer" class="flex h-[50px] w-full items-center justify-between gap-3 px-3.5 text-left text-[15px]">
              <span>{{ $t("隐私政策") }}</span>
              <ChevronRight class="size-4 text-muted-foreground" :stroke-width="1.8" />
            </a>
          </div>
          <p class="mx-1 mt-2 text-xs leading-[18px] text-muted-foreground">{{ $t("界面随客户端一起发布，更新客户端即可用上新界面。") }}</p>
        </template>
        <p v-else class="mx-1 mt-4 text-center text-xs text-muted-foreground">
          <a :href="privacyUrl" target="_blank" rel="noopener noreferrer" class="hover:text-foreground hover:underline">{{ $t("隐私政策") }}</a>
        </p>

        <template v-if="download">
          <a :href="CLIENT_DOWNLOAD_URL" target="_blank" rel="noopener noreferrer" class="mt-5 flex h-[50px] items-center justify-between gap-3 rounded-2xl border bg-panel px-3.5 text-[15px]">
            <span>{{ $t("下载客户端") }}</span>
            <ExternalLink class="size-4 text-muted-foreground" :stroke-width="1.8" />
          </a>
          <p class="mx-1 mt-2 text-xs leading-[18px] text-muted-foreground">{{ $t("Mac、Windows、安卓的安装包在 GitHub 发布页；iOS 见 App Store / TestFlight。") }}</p>
        </template>

        <button type="button" class="mt-5 h-12 rounded-2xl border bg-panel text-[15px] text-[#C4322B] disabled:opacity-60" :disabled="logout.isPending.value" @click="logout.mutate()">{{ $t("退出登录") }}</button>
      </div>
    </main>
  </ScrollPage>
</template>
