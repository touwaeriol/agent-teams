<script setup lang="ts">
import { $t } from "@/i18n";
/** A plan approval in the tray: only its summary (共 N 步 + the first step) and 定位到计划; approving happens on the card in the chat. */
import { computed } from "vue";
import type { QuestionView } from "@/api/views";
import { planOf, planSummary } from "@/lib/pending";

const props = defineProps<{ question: QuestionView }>();
const emit = defineEmits<{ locate: [] }>();
const plan = computed(() => planSummary(planOf(props.question)));
</script>

<template>
  <section :aria-label="$t('{asker} 的计划', { asker: question.asker })" class="flex flex-col gap-2 text-[13px]" data-plan-summary>
    <p>
      <span class="font-mono">{{ question.asker }}</span> {{ $t("的计划等你批准") }}<template v-if="plan.steps"> · {{ $t("共 {n} 步", { n: plan.steps }) }}</template>
    </p>
    <p v-if="plan.first" class="truncate text-muted-foreground">{{ plan.steps ? $t("第一步：{step}", { step: plan.first }) : plan.first }}</p>
    <p class="text-xs text-muted-foreground">{{ $t("计划要看全文，批准和提修改意见在对话里的卡片上做。") }}</p>
    <div class="flex justify-end">
      <button type="button" class="h-8 rounded-lg bg-primary px-3.5 text-primary-foreground max-md:h-10" @click="emit('locate')">{{ $t("定位到计划") }}</button>
    </div>
  </section>
</template>
