<script setup lang="ts">
// Desktop client only: once a new client version has downloaded, a bar offers to restart now or to
// let it install on quit. The site itself never needs this (it updates with the server).
import { Download } from "lucide-vue-next";
import { ref } from "vue";
import { $t } from "@/i18n";
import { currentClient } from "@/lib/clientShell";

const client = currentClient();
const version = ref("");
client?.onUpdate?.((e) => {
  if (e.state === "ready") version.value = e.version;
});
</script>

<template>
  <div v-if="version" role="status" class="flex shrink-0 items-center gap-3 border-b border-[#C9DBFB] bg-[#E8F1FF] px-4 py-2 text-sm">
    <Download class="size-4 text-[#2F6FEB]" :stroke-width="2" />
    <span class="flex-1">{{ $t("客户端新版本 {version} 已下载好，重启后生效。", { version }) }}</span>
    <button type="button" class="rounded-lg bg-[#2F6FEB] px-3 py-1 text-[13px] font-semibold text-white" @click="client?.installUpdate?.()">{{ $t("立即重启") }}</button>
    <button type="button" class="px-2 py-1 text-[13px] text-[#3A3833]" @click="version = ''">{{ $t("退出时再装") }}</button>
  </div>
</template>
