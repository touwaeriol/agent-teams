<script setup lang="ts">
// The small card of a browser tab (in the chat, a sub-agent's card): the page, who is at it and in what state. A click
// opens the picture at that tab.
import { computed } from "vue";
import { CARD } from "@/components/app/chatcards/style";
import { $t } from "@/i18n";
import { browserName, lookOf, removable, shortUrl, tabTitle, tabUser, type Located } from "@/lib/browser/browsers";
import { cn } from "@/lib/utils";
import BrowserIcon from "./BrowserIcon.vue";
import BrowserState from "./BrowserState.vue";
import { useOpenBrowser } from "./viewer";

const props = defineProps<{ at: Located; cid: string; pid: string; class?: string }>();
const { open } = useOpenBrowser();
const own = computed(() => removable(props.at.browser));
</script>

<template>
  <button
    type="button"
    :class="cn(CARD, 'flex w-full max-w-[420px] items-center gap-3 p-2.5 pr-3.5 text-left hover:border-input', $props.class)"
    :aria-label="$t('看标签页：{title}', { title: tabTitle(at.tab) })"
    :data-browser-card="at.tab.id"
    @click.stop="open({ cid, pid, key: at.tab.id })"
  >
    <span class="flex size-11 shrink-0 items-center justify-center rounded-lg bg-raised text-muted-foreground" :title="own ? browserName(at.browser) : undefined"><BrowserIcon :browser="at.browser" class="size-5" /></span>
    <span class="flex min-w-0 flex-1 flex-col gap-0.5">
      <span class="flex min-w-0 items-baseline gap-2"><span class="min-w-0 truncate text-sm font-medium">{{ tabTitle(at.tab) }}</span><span class="min-w-0 shrink-[2] truncate text-xs text-muted-foreground">{{ shortUrl(at.tab.url) }}</span></span>
      <span class="flex min-w-0 items-center gap-2 text-xs text-muted-foreground"><span class="truncate">{{ tabUser(at.browser, at.tab) }}</span><BrowserState :look="lookOf(at.browser, at.tab)" /></span>
    </span>
  </button>
</template>
