<script setup lang="ts">
// The observer's open findings: each is handed to the coordinator (posted as the user's message) or ignored for good.
import { $t } from "@/i18n";
import { RouterLink, useRouter } from "vue-router";
import type { Finding } from "@/api/views";
import { toast } from "@/lib/toast";
import { useMoveFinding } from "./useMoveFinding";

const props = defineProps<{ pid: string; findings: Finding[] }>();
const router = useRouter();
const move = useMoveFinding();

function hand(f: Finding) {
  const { pid } = props;
  move.mutate({ pid, fid: f.id, status: "handed" }, { onSuccess: () => toast($t("已交给统筹处理"), { label: $t("看对话"), onClick: () => void router.push(`/projects/${pid}`) }) });
}
function ignore(f: Finding) {
  const { pid } = props;
  move.mutate({ pid, fid: f.id, status: "ignored" }, { onSuccess: () => toast($t("已忽略，同一件事不再提醒"), { label: $t("撤销"), onClick: () => move.mutate({ pid, fid: f.id, status: "open" }) }) });
}
</script>

<template>
  <p v-if="!findings.length" class="text-[13px] leading-5 text-muted-foreground">{{ $t("暂时没有偏离目标或卡住的提醒。") }}</p>
  <div v-else class="flex flex-col divide-y divide-border/70">
    <div v-for="f in findings" :key="f.id" class="flex flex-col gap-1.5 py-2.5 first:pt-0 last:pb-0" :data-finding="f.id">
      <div class="flex items-baseline justify-between gap-2">
        <span class="at-wrap text-[13.5px] font-medium leading-5">{{ f.title }}</span>
        <RouterLink v-if="f.thread_no" :to="`/projects/${pid}/threads/${f.thread_no}`" class="tap-area shrink-0 font-mono text-xs text-muted-foreground hover:text-foreground hover:underline">#{{ f.thread_no }}</RouterLink>
      </div>
      <p v-if="f.detail" class="at-wrap text-xs leading-[18px] text-muted-foreground">{{ f.detail }}</p>
      <div class="flex items-center gap-2 pt-0.5">
        <el-button size="small" :disabled="move.isPending.value" data-finding-hand @click="hand(f)">{{ $t("交给统筹") }}</el-button>
        <el-button size="small" text class="!ml-0" :disabled="move.isPending.value" data-finding-ignore @click="ignore(f)">{{ $t("忽略") }}</el-button>
      </div>
    </div>
  </div>
</template>
