<script setup lang="ts">
/**
 * Renders the body of one WaitingItem:
 * - question / approval → WaitingCard (fetches or reads cached QuestionView by conversation_id + question_id)
 * - acceptance → ReviewCard (uses passed thread, cached list/waiting thread, or fetches full ThreadView)
 * - other kinds (ai_request, milestones, reminder, stalled, failed, lead_down) → CardFrame with direct action button
 */
import { useQueryClient } from "@tanstack/vue-query";
import { computed } from "vue";
import { RouterLink } from "vue-router";
import { keys, useQuestions, useThread } from "@/api/queries";
import type { ProjectHome, QuestionView, ThreadDetail, ThreadView, WaitingItem, WaitingView } from "@/api/views";
import Loading from "@/components/common/Loading.vue";
import { REVIEW_CARD } from "@/lib/jump";
import { leadOf } from "@/lib/present";
import CardFrame from "./CardFrame.vue";
import ReviewCard from "./ReviewCard.vue";
import type { CardVariant } from "./variant";
import WaitingCard from "./WaitingCard.vue";
import { waitingItemUrl, waitingKindOf } from "./waiting";

const props = withDefaults(
  defineProps<{
    item: WaitingItem;
    variant?: CardVariant;
    thread?: ThreadView;
    threads?: ThreadView[];
    anchor?: string;
  }>(),
  { variant: "soft", thread: undefined, threads: () => [], anchor: REVIEW_CARD },
);

const qc = useQueryClient();
const spec = computed(() => waitingKindOf(props.item.kind));
const isQuestionCard = computed(() => (props.item.kind === "question" || props.item.kind === "approval") && Boolean(props.item.question_id));
const isAcceptance = computed(() => props.item.kind === "acceptance");

const questionsQuery = useQuestions(() => (isQuestionCard.value ? props.item.conversation_id : undefined));
const cachedQuestion = computed<QuestionView | undefined>(() => {
  const qid = props.item.question_id;
  if (!qid) return undefined;
  const fromWaiting = qc.getQueryData<WaitingView>(keys.waiting(props.item.project_id))?.questions?.find((q) => q.id === qid);
  if (fromWaiting) return fromWaiting;
  return qc.getQueryData<ThreadDetail>(keys.thread(props.item.conversation_id))?.questions?.find((q) => q.id === qid);
});
const question = computed<QuestionView | undefined>(() => questionsQuery.data.value?.find((q) => q.id === props.item.question_id) ?? cachedQuestion.value);
const questionLoading = computed(() => isQuestionCard.value && !question.value && questionsQuery.isLoading.value);

const matchIn = (list: ThreadView[] | undefined) =>
  list?.find((t) => t.id === props.item.conversation_id || (props.item.thread_no !== null && t.no === props.item.thread_no));
const matchedPropThread = computed(() =>
  props.thread && (props.thread.id === props.item.conversation_id || (props.item.thread_no !== null && props.thread.no === props.item.thread_no))
    ? props.thread
    : matchIn(props.threads),
);
const threadQuery = useThread(() => (isAcceptance.value && !matchedPropThread.value ? props.item.conversation_id : undefined));
const cachedThread = computed<ThreadView | undefined>(() => {
  if (matchedPropThread.value) return matchedPropThread.value;
  const hit =
    matchIn(qc.getQueryData<ThreadView[]>(keys.threads(props.item.project_id))) ??
    matchIn(qc.getQueryData<ProjectHome>(keys.home(props.item.project_id))?.threads);
  if (hit) return hit;
  return qc.getQueryData<WaitingView>(keys.waiting(props.item.project_id))?.reviews?.find((t) => t.id === props.item.conversation_id);
});
const reviewThread = computed<ThreadView | undefined>(() => matchedPropThread.value ?? threadQuery.data.value ?? cachedThread.value);
const threadLoading = computed(() => isAcceptance.value && !reviewThread.value && threadQuery.isLoading.value);

const leadName = computed(() => {
  if (props.item.thread_no === null) return undefined;
  const t =
    matchedPropThread.value ??
    qc.getQueryData<ThreadDetail>(keys.thread(props.item.conversation_id)) ??
    matchIn(qc.getQueryData<ThreadView[]>(keys.threads(props.item.project_id))) ??
    matchIn(qc.getQueryData<ProjectHome>(keys.home(props.item.project_id))?.threads);
  return t ? leadOf(t)?.name : undefined;
});
</script>

<template>
  <template v-if="isQuestionCard">
    <WaitingCard v-if="question" :cid="item.conversation_id" :pid="item.project_id" :question="question" :variant="variant" :lead-name="leadName" />
    <Loading v-else-if="questionLoading" class="py-4" />
    <CardFrame v-else :variant="variant" :label="item.title || spec.label">
      <template #head>
        <span class="font-medium text-foreground">{{ item.title }}</span>
        <span :class="['shrink-0 text-xs', spec.tone]">{{ spec.label }}</span>
      </template>
      <p v-if="item.detail" class="text-xs leading-5 text-muted-foreground">{{ item.detail }}</p>
      <div class="flex items-center gap-2">
        <RouterLink :to="waitingItemUrl(item)" class="inline-flex h-8 items-center rounded-lg bg-primary px-3 text-[13px] font-medium text-primary-foreground hover:opacity-90" data-waiting-direct>{{ spec.actionLabel }}</RouterLink>
      </div>
    </CardFrame>
  </template>
  <template v-else-if="isAcceptance">
    <ReviewCard v-if="reviewThread" :thread="reviewThread" :variant="variant" :anchor="anchor" />
    <Loading v-else-if="threadLoading" class="py-4" />
    <CardFrame v-else :variant="variant" :label="item.title || spec.label">
      <template #head>
        <span class="font-medium text-foreground">{{ item.title }}</span>
        <span :class="['shrink-0 text-xs', spec.tone]">{{ spec.label }}</span>
      </template>
      <p v-if="item.detail" class="text-xs leading-5 text-muted-foreground">{{ item.detail }}</p>
      <div class="flex items-center gap-2">
        <RouterLink :to="waitingItemUrl(item)" class="inline-flex h-8 items-center rounded-lg bg-primary px-3 text-[13px] font-medium text-primary-foreground hover:opacity-90" data-waiting-direct>{{ spec.actionLabel }}</RouterLink>
      </div>
    </CardFrame>
  </template>
  <CardFrame v-else :variant="variant" :label="item.title || spec.label">
    <template #head>
      <span class="font-medium text-foreground">{{ item.title }}</span>
      <span :class="['shrink-0 text-xs', spec.tone]">{{ spec.label }}</span>
    </template>
    <p v-if="item.detail" class="text-xs leading-5 text-muted-foreground">{{ item.detail }}</p>
    <div class="flex items-center gap-2">
      <RouterLink :to="waitingItemUrl(item)" class="inline-flex h-8 items-center rounded-lg bg-primary px-3 text-[13px] font-medium text-primary-foreground hover:opacity-90" data-waiting-direct>{{ spec.actionLabel }}</RouterLink>
    </div>
  </CardFrame>
</template>
