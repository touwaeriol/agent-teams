<script setup lang="ts">
// /me (我的, phones' third tab): the account, shortcuts to the settings that live on the server, and
// inside a client the settings that live on this device (server, updates). Signing out ends here.
import { $t } from "@/i18n";
import { useQueryClient } from "@tanstack/vue-query";
import { ChevronRight } from "lucide-vue-next";
import { computed } from "vue";
import { RouterLink } from "vue-router";
import { auth } from "@/api/actions";
import { useAction } from "@/api/mutations";
import { keys, useMe, useNodes } from "@/api/queries";
import Initial from "@/components/app/Initial.vue";
import LanguageMenu from "@/components/app/language/LanguageMenu.vue";
import SwitchServerButton from "@/components/app/shell/SwitchServerButton.vue";
import NavBar from "@/components/shell/NavBar.vue";
import { useNavMode } from "@/components/shell/nav";
import { settingsGroups } from "@/components/shell/settingsPages";
import { summarizeNodes } from "@/components/shell/nodes";
import { currentClient } from "@/lib/clientShell";

const me = useMe();
const nodes = useNodes();
const client = currentClient();
const host = location.host;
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
  { to: "/settings/team", label: $t("全部设置"), value: "" },
]);
// The one-column layout has no settings sidebar: every settings (and, for admins, admin) page is listed here, from the
// same definition as SettingsNav. Wider windows keep the short account list.
const mode = useNavMode();
const sections = computed(() => {
  if (mode.value.list) return [{ title: $t("账号（服务器上的设置，网页版相同）"), rows: ACCOUNT.value }];
  return settingsGroups(user.value?.role === "admin").map((g) => ({
    title: g.title,
    rows: g.items.map((i) => ({ to: i.to, label: i.label, value: i.to === "/settings/nodes" ? nodeText.value : "" })),
  }));
});
const qc = useQueryClient();
const logout = useAction(() => auth.logout(), { onSuccess: () => qc.setQueryData(keys.me, null) });
</script>

<template>
  <div>
    <NavBar :title="$t('我的')" large />
    <main class="px-4 pb-24 pt-4 single:pt-0 sm:px-8 sm:pt-10">
      <div v-if="user" class="mx-auto flex max-w-[560px] flex-col">
        <div class="flex items-center gap-2 single:hidden">
          <h1 class="flex-1 text-2xl font-semibold">{{ $t("我的") }}</h1>
        </div>
        <div class="mt-3.5 flex items-center gap-3 rounded-2xl border bg-panel p-3.5">
          <Initial :name="name" bg="#F4E3D7" fg="#A24E1E" :size="48" round />
          <span class="flex min-w-0 flex-1 flex-col">
            <b class="text-base">{{ name }}</b>
            <span class="truncate text-[13px] text-muted-foreground">{{ user.role === "admin" ? $t("管理员") : $t("成员") }} · {{ user.email }}</span>
          </span>
          <SwitchServerButton />
          <LanguageMenu />
        </div>

        <template v-for="sec in sections" :key="sec.title">
          <h2 class="mx-1 mb-2 mt-5 text-[13px] font-semibold text-muted-foreground">{{ sec.title }}</h2>
          <div class="overflow-hidden rounded-2xl border bg-panel" :data-me-section="sec.title">
            <RouterLink v-for="row in sec.rows" :key="row.label" :to="row.to" class="flex h-[50px] items-center justify-between gap-3 border-b border-[#F0EEE9] px-3.5 text-[15px] last:border-b-0">
              <span>{{ row.label }}</span>
              <span class="flex items-center gap-1 text-sm text-muted-foreground">{{ row.value }}<ChevronRight class="size-4" :stroke-width="1.8" /></span>
            </RouterLink>
          </div>
        </template>

        <template v-if="client">
          <h2 class="mx-1 mb-2 mt-5 text-[13px] font-semibold text-muted-foreground">{{ $t("客户端（只存在这台设备上）") }}</h2>
          <div class="overflow-hidden rounded-2xl border bg-panel">
            <button type="button" class="flex min-h-[56px] w-full items-center justify-between gap-3 border-b border-[#F0EEE9] px-3.5 text-left text-[15px]" @click="client.switchServer()">
              <span>{{ $t("服务器") }}</span>
              <span class="text-right text-[13px] leading-[17px] text-muted-foreground">{{ host }}<br /><span class="text-[#2F6FEB]">{{ $t("更换") }} ›</span></span>
            </button>
            <button type="button" class="flex h-[50px] w-full items-center justify-between gap-3 px-3.5 text-left text-[15px]" @click="client.openSettings()">
              <span>{{ $t("更新与版本") }}</span>
              <ChevronRight class="size-4 text-muted-foreground" :stroke-width="1.8" />
            </button>
          </div>
          <p class="mx-1 mt-2 text-xs leading-[18px] text-muted-foreground">{{ $t("页面随服务器更新，客户端本身才需要更新。") }}</p>
        </template>

        <button type="button" class="mt-5 h-12 rounded-2xl border bg-panel text-[15px] text-[#C4322B] disabled:opacity-60" :disabled="logout.isPending.value" @click="logout.mutate()">{{ $t("退出登录") }}</button>
      </div>
    </main>
  </div>
</template>
