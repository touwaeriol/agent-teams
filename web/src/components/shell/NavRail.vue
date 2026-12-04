<script setup lang="ts">
// The navigation rail (#107 design §3, §5): the tab bar's three entries down the left edge, with 新建 (新项目 / 新会话)
// on top, for medium windows (700–1023, beside the shell's list column) and Android's short landscape phones. A pill
// marks the current entry, 收件箱 carries the waiting count; it pads for the status bar, notch and home indicator.
import { Plus } from "lucide-vue-next";
import { computed } from "vue";
import { useRouter } from "vue-router";
import { $t } from "@/i18n";
import DropdownMenu from "@/components/common/DropdownMenu.vue";
import { cn } from "@/lib/utils";
import NavBadge from "./NavBadge.vue";
import { tabs, useInboxCount, useTabs } from "./nav";

const router = useRouter();
const { active, open } = useTabs();
const count = useInboxCount();
const items = computed(tabs);
const NEW: Record<string, string> = { project: "/projects/new", session: "/sessions/new" };
</script>

<template>
  <nav class="flex h-full w-20 shrink-0 flex-col items-center gap-3 border-r bg-sidebar pb-safe pl-safe pt-safe" :aria-label="$t('导航')" data-nav-rail>
    <DropdownMenu class="mt-3" @command="(c: string) => router.push(NEW[c])">
      <button type="button" :aria-label="$t('新建')" :title="$t('新建')" class="flex size-14 items-center justify-center rounded-2xl bg-primary text-primary-foreground shadow-sm transition active:scale-95">
        <Plus class="size-6" :stroke-width="2" />
      </button>
      <template #menu>
        <el-dropdown-item command="project">{{ $t("新项目") }}</el-dropdown-item>
        <el-dropdown-item command="session">{{ $t("新建会话") }}</el-dropdown-item>
      </template>
    </DropdownMenu>
    <a
      v-for="item in items"
      :key="item.tab"
      :href="item.to"
      :aria-current="item.tab === active ? 'page' : undefined"
      :class="cn('flex w-full flex-col items-center gap-1 py-1 text-xs font-medium text-muted-foreground', item.tab === active && 'text-foreground')"
      :data-tab="item.tab"
      @click.prevent="open(item)"
    >
      <span :class="cn('relative flex h-8 w-14 items-center justify-center rounded-full transition-colors hover:bg-accent/60', item.tab === active && 'bg-accent')">
        <component :is="item.icon" class="size-6" :stroke-width="item.tab === active ? 2.2 : 1.8" />
        <NavBadge v-if="item.tab === 'inbox'" :count="count" />
      </span>
      {{ item.label }}
    </a>
  </nav>
</template>
