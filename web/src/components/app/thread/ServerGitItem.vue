<script setup lang="ts">
import { $t } from "@/i18n";
/** One request: who asks, the platform's warning, 允许 / 拒绝 (the answer values the server checks stay Chinese). Drawn in the pending-cards tray (no frame of its own). */
import { ref } from "vue";
import type { QuestionView } from "@/api/views";
import CardButton from "../cards/CardButton.vue";
import { useAnswer } from "../cards/useAnswer";

const props = defineProps<{ pid: string; cid: string; q: QuestionView }>();
const answer = useAnswer(() => props.cid, () => props.q, () => props.pid);
const picked = ref<string>();
const send = (v: "允许" | "拒绝") => {
  picked.value = v;
  answer.mutate({ answer: v });
};
</script>

<template>
  <div role="alertdialog" :aria-label="$t('允许把仓库凭据发到服务器吗？')">
    <div class="mb-1 text-[13px] font-medium">
      {{ $t("{asker} 想把仓库 {repo} 的凭据装到服务器 {server}", { asker: q.asker, repo: q.detail.server_git?.repo ?? "", server: q.detail.server_git?.server ?? "" }) }}
    </div>
    <p class="mb-2.5 whitespace-pre-wrap text-xs text-muted-foreground">{{ q.text }}</p>
    <div class="flex justify-end gap-2">
      <CardButton kind="danger" variant="tray" :busy="answer.isPending.value && picked === '拒绝'" :disabled="answer.isPending.value" @click="send('拒绝')">{{ $t("拒绝") }}</CardButton>
      <CardButton kind="primary" variant="tray" :busy="answer.isPending.value && picked === '允许'" :disabled="answer.isPending.value" @click="send('允许')">{{ $t("允许") }}</CardButton>
    </div>
  </div>
</template>
