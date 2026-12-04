<script setup lang="ts">
// 更换服务器: only inside the mobile client (lib/clientShell.ts); the desktop client has it in its menu.
// `text` (sign-in pages): the server's address with a link to change it.
import { ArrowLeftRight } from "lucide-vue-next";
import { $t } from "@/i18n";
import { currentClient, currentServerHost } from "@/lib/clientShell";

defineProps<{ text?: boolean }>();
const client = currentClient();
const host = currentServerHost();
</script>

<template>
  <template v-if="client">
    <button v-if="text" type="button" class="inline-flex items-center gap-1.5 rounded-full border px-3 py-1 text-[13px] text-muted-foreground hover:text-foreground" @click="client.switchServer()">
      <span class="size-1.5 rounded-full bg-[#2E7D4F]" />
      {{ host }} · {{ $t("更换服务器") }}
    </button>
    <button v-else type="button" :aria-label="$t('更换服务器')" :title="$t('更换服务器')" class="flex size-8 items-center justify-center rounded-lg text-[#4A4843] hover:bg-accent" @click="client.switchServer()">
      <ArrowLeftRight class="size-4" :stroke-width="1.8" />
    </button>
  </template>
</template>
