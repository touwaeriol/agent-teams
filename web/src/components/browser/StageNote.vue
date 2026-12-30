<script setup lang="ts">
// Over the picture while there is no live one: 正在生成, 排队中, 闲置已关闭, 重连中, 打不开.
import { CircleAlert, Hourglass, Moon } from "lucide-vue-next";
import { computed } from "vue";
import Spinner from "@/components/common/Spinner.vue";
import type { BrowserView } from "@/api/views";
import { $t, serverText } from "@/i18n";
import type { StagePhase } from "@/lib/browser/browsers";

const props = defineProps<{ browser: BrowserView; phase: Exclude<StagePhase, "live">; busy?: boolean; /** Nothing was opened in it yet. */ unused?: boolean }>();
const emit = defineEmits<{ open: [] }>();
const NOTES: Record<typeof props.phase, { title: string; text: () => string; action?: string }> = {
  starting: { title: $t("正在生成浏览器"), text: () => $t("一般几秒就好") },
  queued: { title: $t("排队中"), text: () => serverText({ key: props.browser.error }) || $t("有空位就自动打开") },
  idle: { title: $t("闲置已关闭"), text: () => (props.browser.kind === "project" ? $t("登录还在") : $t("一段时间没有人用")), action: $t("重新打开") },
  reconnecting: { title: $t("连接断开，正在重连"), text: () => $t("员工还在继续") },
  failed: { title: $t("浏览器打不开"), text: () => serverText({ key: props.browser.error }) || $t("云端没有响应"), action: $t("重试") },
};
const UNUSED = { title: $t("还没有打开网页"), text: () => $t("员工要看网页时会自己打开，你也可以先开一个。"), action: $t("打开") };
const note = computed(() => (props.unused && props.phase === "idle" ? UNUSED : NOTES[props.phase]));
</script>

<template>
  <component :is="note.action ? 'button' : 'div'" :type="note.action && 'button'" :disabled="note.action ? busy : undefined" class="absolute inset-0 flex w-full items-center justify-center p-3 text-left" :data-browser-note="phase" @click="note.action && emit('open')">
    <span role="status" class="flex max-w-full items-center gap-3 rounded-xl border bg-panel px-4 py-3 shadow-[0_4px_20px_-6px_rgba(0,0,0,0.25)]">
      <Moon v-if="phase === 'idle'" class="size-[18px] shrink-0 text-muted-foreground" :stroke-width="1.8" />
      <Hourglass v-else-if="phase === 'queued'" class="size-[18px] shrink-0 text-warn" :stroke-width="1.8" />
      <CircleAlert v-else-if="phase === 'failed'" class="size-[18px] shrink-0 text-destructive" :stroke-width="1.8" />
      <Spinner v-else class="size-4 shrink-0 text-info" decorative />
      <span class="flex min-w-0 flex-col"><span class="text-sm font-medium leading-[22px]">{{ note.title }}</span><span class="line-clamp-3 text-xs leading-5 text-muted-foreground">{{ note.text() }}</span></span>
      <span v-if="note.action" class="flex h-8 shrink-0 items-center gap-1.5 rounded-lg bg-primary px-3 text-[13px] text-primary-foreground" data-browser-reopen><Spinner v-if="busy" class="size-3.5" decorative />{{ note.action }}</span>
    </span>
  </component>
</template>
