<script setup lang="ts">
// The one way to a task's or session's browsers, wherever the page has room for it: an icon in the header on wide windows,
// a pill above the message box in a phone's chat (once there is a tab), a row on a phone's task page. No numbers: a dot says
// that something happens (green, pulsing) or that a tab waits for the user (orange). Nothing without a browser service.
import { ChevronRight, Globe } from "lucide-vue-next";
import { computed } from "vue";
import { useBrowsers } from "@/api/queries";
import { useSingleColumn } from "@/components/shell/nav";
import { $t } from "@/i18n";
import { helpKind, located, mainTab } from "@/lib/browser/browsers";
import { cn } from "@/lib/utils";
import { useOpenBrowser } from "./viewer";

const props = defineProps<{ cid: string | undefined; pid: string; place: "header" | "composer" | "page" }>();
const phone = useSingleColumn();
const { open } = useOpenBrowser();
const fits = computed(() => Boolean(props.cid) && (props.place === "header") !== phone.value);
const { data } = useBrowsers(() => (fits.value ? props.cid : undefined));
const list = computed(() => located(data.value));
const main = computed(() => mainTab(list.value));
const shown = computed(() => fits.value && data.value !== null && (props.place !== "composer" || Boolean(main.value)));
const look = computed(() => {
  const asking = list.value.find((l) => l.tab.asking)?.tab.asking;
  if (asking) return { text: helpKind(asking.what).waiting, dot: "bg-warn", tone: "text-warn", moving: false };
  if (list.value.some((l) => l.tab.busy && l.browser.phase === "live")) return { text: $t("有员工在操作"), dot: "bg-ok", tone: "text-ok", moving: true };
  return { text: list.value.length ? $t("空闲") : $t("还没有打开网页"), dot: "", tone: "text-muted-foreground", moving: false };
});
const label = computed(() => $t("浏览器：{state}", { state: look.value.text }));
const go = () => open({ cid: props.cid!, pid: props.pid, key: main.value?.tab.id ?? "" });
</script>

<template>
  <button v-if="shown && place === 'page'" type="button" class="flex w-full items-center gap-3 rounded-xl border bg-panel px-3.5 py-3 text-left hover:bg-raised/50" data-browser-entry @click="go">
    <Globe class="size-5 shrink-0 text-muted-foreground" :stroke-width="1.7" aria-hidden="true" />
    <span class="flex min-w-0 flex-1 flex-col gap-0.5">
      <span class="text-sm">{{ $t("浏览器") }}</span>
      <span :class="['flex items-center gap-1.5 text-xs', look.tone]"><span v-if="look.dot" :class="['size-1.5 rounded-full', look.dot, look.moving && 'motion-on:animate-pulse']" aria-hidden="true" />{{ look.text }}</span>
    </span>
    <ChevronRight class="size-4 shrink-0 text-muted-foreground" :stroke-width="1.8" aria-hidden="true" />
  </button>
  <button
    v-else-if="shown"
    type="button"
    :aria-label="label"
    :title="label"
    :class="cn('relative flex shrink-0 items-center gap-1 border border-transparent text-xs text-[#4A4843] transition-colors dark:text-foreground/80', place === 'header' ? 'h-8 rounded-lg px-1.5 hover:bg-raised' : 'h-7 rounded-full border-border bg-panel px-2.5')"
    data-browser-entry
    @click="go"
  >
    <Globe :class="place === 'header' ? 'size-[17px]' : 'size-[15px]'" :stroke-width="1.8" />
    <span v-if="place === 'composer'">{{ $t("浏览器") }}</span>
    <span v-if="look.dot" :class="['absolute size-2 rounded-full ring-2 ring-panel', place === 'header' ? 'right-0.5 top-1' : '-right-0.5 -top-0.5', look.dot, look.moving && 'motion-on:animate-pulse']" aria-hidden="true" data-browser-dot />
  </button>
</template>
