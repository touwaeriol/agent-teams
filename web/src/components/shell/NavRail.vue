<script setup lang="ts">
// The navigation rail (#107 design §3, §5): the tab bar's three entries down the left edge, with 新建 (新项目 / 新会话)
// on top, for medium windows (700–1023, beside the shell's list column) and Android's short landscape phones. A pill
// marks the current entry, 收件箱 carries the waiting count; it pads for the status bar, notch and home indicator, and
// grows by the notch side's inset so the entries (and the badge over the pill's edge) keep their full width.
import { computed } from "vue";
import { $t } from "@/i18n";
import { cn } from "@/lib/utils";
import NavBadge from "./NavBadge.vue";
import NewMenu from "./NewMenu.vue";
import { tabs, useInboxCount, useTabs } from "./nav";

const { active, open } = useTabs();
const count = useInboxCount();
const items = computed(tabs);
</script>

<template>
  <nav class="flex h-full w-[calc(5rem+var(--safe-left))] shrink-0 flex-col items-center gap-3 border-r bg-sidebar pb-safe pl-safe pt-safe" :aria-label="$t('导航')" data-nav-rail>
    <NewMenu class="mt-3" button-class="flex size-14 items-center justify-center rounded-2xl bg-primary text-primary-foreground shadow-sm transition active:scale-95" />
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
