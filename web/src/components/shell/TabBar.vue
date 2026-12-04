<script setup lang="ts">
// The phone tab bar (#107 design §2, §5): 项目 / 收件箱 (with the waiting count) / 我的, under the page in the shell's
// page column, over the home indicator. iOS: 49pt, frosted, icon over a 10pt label (icon beside the label in a
// short landscape window); Android: 80dp with a pill behind the selected icon. Hidden while the keyboard is up.
import { computed } from "vue";
import { $t } from "@/i18n";
import { usePane } from "@/lib/layout";
import { usePlatform } from "@/lib/platform";
import { cn } from "@/lib/utils";
import NavBadge from "./NavBadge.vue";
import { tabs, useInboxCount, useTabs } from "./nav";

const { active, open } = useTabs();
const count = useInboxCount();
const pane = usePane();
const android = usePlatform().platform === "android";
const short = computed(() => pane.value.short);
const items = computed(tabs);
// One layout class per case: merged gap utilities would cancel each other (the later gap-0.5 used to beat gap-3).
// Beside the label the badge overhangs the icon by 10px, so the gap leaves room for it.
const linkLayout = computed(() =>
  android ? "flex-col gap-1 text-xs" : short.value ? "flex-row gap-3.5 text-[10px]" : "flex-col gap-0.5 text-[10px]",
);
</script>

<template>
  <nav
    :class="cn('hide-on-keyboard shrink-0 border-t pb-safe', android ? 'bg-sidebar' : 'bg-panel/85 backdrop-blur-xl backdrop-saturate-150')"
    :aria-label="$t('导航')"
    data-tab-bar
  >
    <ul :class="cn('flex', android ? 'h-20' : short ? 'h-11' : 'h-[49px]')">
      <li v-for="item in items" :key="item.tab" class="flex flex-1">
        <a
          :href="item.to"
          :aria-current="item.tab === active ? 'page' : undefined"
          :class="
            cn(
              'relative flex flex-1 items-center justify-center text-muted-foreground',
              'font-medium',
              linkLayout,
              item.tab === active && (android ? 'text-foreground' : 'text-primary'),
            )
          "
          :data-tab="item.tab"
          @click.prevent="open(item)"
        >
          <span :class="cn('relative flex items-center justify-center', android && 'h-8 w-16 rounded-full transition-colors', android && item.tab === active && 'bg-accent')">
            <component :is="item.icon" class="size-6" :stroke-width="item.tab === active ? 2.2 : 1.8" />
            <NavBadge v-if="item.tab === 'inbox'" :count="count" />
          </span>
          <span :class="short && !android && 'text-xs'">{{ item.label }}</span>
        </a>
      </li>
    </ul>
  </nav>
</template>
