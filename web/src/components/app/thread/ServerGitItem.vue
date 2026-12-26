<script setup lang="ts">
import { $t } from "@/i18n";
/** A request to put a repository credential on a server, drawn in the chat where it was asked (open ones only): who asks, the platform's warning, 允许 / 拒绝 (the answer values the server checks stay Chinese). */
import { ref } from "vue";
import type { QuestionView } from "@/api/views";
import CardActions from "../cards/CardActions.vue";
import CardButton from "../cards/CardButton.vue";
import CardFrame from "../cards/CardFrame.vue";
import { useAnswer } from "../cards/useAnswer";
import type { CardVariant } from "../cards/variant";
import { personName, personPrefix } from "@/lib/people";

const props = withDefaults(defineProps<{ pid: string; cid: string; q: QuestionView; variant?: CardVariant }>(), { variant: "soft" });
const answer = useAnswer(() => props.cid, () => props.q, () => props.pid);
const picked = ref<string>();
const send = (v: "允许" | "拒绝") => {
  picked.value = v;
  answer.mutate({ answer: v });
};
</script>

<template>
  <CardFrame role="alertdialog" :variant="variant" :label="$t('允许把仓库凭据发到服务器吗？')">
    <template #head>
      <span class="font-medium">
        {{ $t("{who}想把仓库 {repo} 的凭据装到服务器 {server}", { who: personPrefix(personName(q.asker)), repo: q.detail.server_git?.repo ?? "", server: q.detail.server_git?.server ?? "" }) }}
      </span>
    </template>
    <p class="whitespace-pre-wrap text-xs text-muted-foreground">{{ q.text }}</p>
    <CardActions :variant="variant" :count="2">
      <CardButton kind="primary" :variant="variant" :busy="answer.isPending.value && picked === '允许'" :disabled="answer.isPending.value" @click="send('允许')">{{ $t("允许") }}</CardButton>
      <CardButton kind="danger" :variant="variant" :busy="answer.isPending.value && picked === '拒绝'" :disabled="answer.isPending.value" @click="send('拒绝')">{{ $t("拒绝") }}</CardButton>
    </CardActions>
  </CardFrame>
</template>
