<script setup lang="ts">
// Phones: the bottom tabs 项目 / 待处理 / 我的 on those three pages (inside a project or thread the
// page's own back button takes over). Hidden from md up, where the sidebar does the job.
import { $t } from "@/i18n";
import { FolderClosed, Inbox, UserRound } from "lucide-vue-next";
import { computed } from "vue";
import { RouterLink, useRoute } from "vue-router";
import { useProjects } from "@/api/queries";
import { inboxCount } from "@/lib/inbox";
import { cn } from "@/lib/utils";
import { isTabPage } from "./tabs";

const route = useRoute();
const projects = useProjects();
const count = computed(() => inboxCount(projects.data.value ?? []));
const TABS = [
  { to: "/projects", label: $t("项目"), icon: FolderClosed },
  { to: "/inbox", label: $t("待处理"), icon: Inbox },
  { to: "/me", label: $t("我的"), icon: UserRound },
];
</script>

<template>
  <nav v-if="isTabPage(route.path)" :aria-label="$t('主导航')" class="grid shrink-0 grid-cols-3 border-t bg-panel pb-[max(env(safe-area-inset-bottom),8px)] pt-2 md:hidden">
    <RouterLink v-for="t in TABS" :key="t.to" :to="t.to" :class="cn('relative flex flex-col items-center gap-1 text-[11px]', route.path === t.to ? 'font-semibold text-foreground' : 'text-muted-foreground')">
      <component :is="t.icon" class="size-6" :stroke-width="1.9" />
      {{ t.label }}
      <span v-if="t.to === '/inbox' && count > 0" class="absolute -top-0.5 left-1/2 ml-2 flex h-[18px] min-w-[18px] items-center justify-center rounded-full bg-[#C2570C] px-1.5 text-[11px] font-semibold text-white">{{ count }}</span>
    </RouterLink>
  </nav>
</template>
