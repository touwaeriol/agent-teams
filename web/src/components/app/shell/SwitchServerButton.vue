<script setup lang="ts">
// 切换服务器: only inside the desktop / mobile client (lib/clientShell.ts), never in a browser.
import { ArrowLeftRight } from "lucide-vue-next";
import { $t } from "@/i18n";
import { switchServerAction, type ShellWindow } from "@/lib/clientShell";

defineProps<{ text?: boolean }>();
const action = switchServerAction(window as unknown as ShellWindow);
</script>

<template>
  <template v-if="action">
    <button v-if="text" type="button" class="text-[13px] text-muted-foreground hover:text-foreground" @click="action()">{{ $t("切换服务器") }}</button>
    <button v-else type="button" :aria-label="$t('切换服务器')" :title="$t('切换服务器')" class="flex size-8 items-center justify-center rounded-lg text-[#4A4843] hover:bg-accent" @click="action()">
      <ArrowLeftRight class="size-4" :stroke-width="1.8" />
    </button>
  </template>
</template>
