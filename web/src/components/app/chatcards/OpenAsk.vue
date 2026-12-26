<script setup lang="ts">
import { $t } from "@/i18n";
/** An open question: pick (A/B/C…) or write 其他, then submit (or Enter in 其他); single one-click questions answer on pick. */
import { computed, ref } from "vue";
import { conversations } from "@/api/actions";
import { useAction } from "@/api/mutations";
import { keys, threadKeys, waitingKeys } from "@/api/queries";
import type { AskChoice, AskItem, QuestionView } from "@/api/views";
import Spinner from "@/components/common/Spinner.vue";
import { answerBody, complete, emptyChoices, oneClick, toggle, typeOther } from "@/lib/ask";
import { cn } from "@/lib/utils";
import AskBlock from "./AskBlock.vue";
import { CARD } from "./style";
import { personName } from "@/lib/people";
import { useAnswered } from "../cards/waiting";

const props = defineProps<{ cid: string; pid: string; question: QuestionView; items: AskItem[]; who?: string }>();
const choices = ref<AskChoice[]>(emptyChoices(props.items));
const answered = useAnswered();
const answer = useAction(
  (c: AskChoice[]) => {
    const body = answerBody(props.question, c);
    return conversations.answer(props.cid, props.question.id, body.answer, undefined, body.answers);
  },
  // A thread's conversation id is its thread id: its full view (open questions) is stale too.
  { invalidate: () => [keys.questions(props.cid), ...waitingKeys(props.pid), ...threadKeys(props.pid, props.cid)], onSuccess: () => answered?.(props.question) },
);
const quick = computed(() => oneClick(props.items));
const set = (i: number, c: AskChoice) => (choices.value = choices.value.map((x, j) => (j === i ? c : x)));
function pick(i: number, label: string) {
  const next = toggle(choices.value[i], label, Boolean(props.items[i].multi_select));
  if (quick.value && next.selected.length) return answer.mutate([next]);
  set(i, next);
}
const submit = () => complete(choices.value) && !answer.isPending.value && answer.mutate(choices.value);
const showSubmit = computed(() => !quick.value || Boolean(choices.value[0]?.other));
</script>

<template>
  <section :aria-label="$t('{n} 的提问', { n: who ?? personName(question.asker) })" :class="cn(CARD, 'flex flex-col gap-4 px-4 py-3.5')">
    <AskBlock
      v-for="(item, i) in items"
      :key="i"
      :item="item"
      :choice="choices[i]"
      :busy="answer.isPending.value"
      :who="i === 0 ? who : undefined"
      @pick="(l) => pick(i, l)"
      @other="(t) => set(i, typeOther(choices[i], t, Boolean(item.multi_select)))"
      @submit="submit"
    />
    <div v-if="showSubmit || answer.isPending.value" class="flex items-center justify-end gap-2">
      <Spinner v-if="answer.isPending.value" class="size-3.5" />
      <button
        v-if="showSubmit"
        type="button"
        :disabled="!complete(choices) || answer.isPending.value"
        class="h-8 rounded-lg bg-primary px-3.5 text-[13px] text-primary-foreground disabled:opacity-40"
        @click="submit"
      >
        {{ $t("提交") }}
      </button>
    </div>
  </section>
</template>
