<script setup lang="ts">
import { $t } from "@/i18n";
/**
 * You and the lead: the brief the thread was opened with first, then the lead's messages as
 * Markdown, yours as bubbles, open cards where they were asked. While the thread is queued or
 * running and the lead has neither spoken nor asked yet, a quiet "组长正在阅读任务…" sits under it
 * (a lead that is down gets the thread's phase line instead).
 * Older threads with no brief and no messages keep the plain empty state.
 */
import { computed } from "vue";
import { flattenMessages, useMessages, useQuestions } from "@/api/queries";
import type { QuestionView, ThreadView } from "@/api/views";
import { chatQuestions } from "@/lib/ask";
import { chatProgress } from "@/lib/chatProgress";
import { useJumpQuery } from "@/lib/jump";
import { isStreaming } from "@/lib/liveDeltas";
import { sessionChat, threadChat } from "@/lib/chat";
import { leadOf, showReviewCard } from "@/lib/present";
import Chat from "../Chat.vue";
import ProgressLine from "../ProgressLine.vue";
import ReviewCard from "../cards/ReviewCard.vue";
import WaitingCard from "../cards/WaitingCard.vue";
import Spin from "../Spin.vue";
import { leadCanRead, leadReading } from "./detail";
import DispatchMessage from "./DispatchMessage.vue";
import ThreadDeliverables from "./ThreadDeliverables.vue";
import TypingLine from "./TypingLine.vue";

const props = defineProps<{ pid: string; thread: ThreadView; compact: boolean; session?: boolean }>();
const who = computed(() => (props.session ? $t("员工") : $t("组长")));
/** A session's employee is named by its role (工程师), not its internal handle (lead-1). */
const speaker = computed(() => (props.session ? leadOf(props.thread)?.title || $t("员工") : undefined));
const questions = useQuestions(() => props.thread.id);
// ?msg=<id> (a notify_user link) and ?card=<id>: scroll there once the chat is loaded (a card only when
// this chat holds it); ?card=review: the thread's ReviewCard.
useJumpQuery(() => props.thread.id, { messages: true, review: () => !props.session });
const lead = computed(() => leadOf(props.thread)?.name);
const inserts = computed(() => chatQuestions(questions.data.value).map((q: QuestionView) => ({ key: q.id, at: q.created_at, question: q })));
// Same query as the chat's (shared cache): has the lead said anything yet?
const messages = useMessages(() => props.thread.id);
// The user's last message not answered yet: how far it got, in place of the thread's phase line.
// A draft of the lead's reply being written (lib/liveDeltas.ts) shows the progress by itself.
const streaming = computed(() => isStreaming(props.thread.id, flattenMessages(messages.data.value)));
const progress = computed(() => chatProgress(flattenMessages(messages.data.value), leadOf(props.thread), streaming.value));
// Only while the thread is queued or the lead is up and at it, before the lead's first message or question card.
const reading = computed(
  () =>
    !progress.value &&
    !streaming.value &&
    leadCanRead(props.thread) &&
    !messages.isLoading.value &&
    inserts.value.length === 0 &&
    leadReading(flattenMessages(messages.data.value), messages.hasNextPage.value),
);
// While the lead reads, the reading line stands in for "正在唤醒组长 / 组长正在回复"; a queued thread still says so.
const typing = computed(() => !reading.value || props.thread.status === "queued");
/** The thread has reported (in review) or ended: list everything it published under the chat. */
const ended = computed(() => ["review", "done", "failed", "archived"].includes(props.thread.status));
const dispatched = computed(() => (props.thread.dispatch && props.thread.brief.trim() ? props.thread.dispatch : null));
</script>

<template>
  <Chat :cid="thread.id" :pid="pid" :select="session ? sessionChat : threadChat" :inserts="inserts" :compact="compact" speaker-color="#2F6FDB" :speaker-name="speaker">
    <template #before><DispatchMessage v-if="dispatched" :brief="thread.brief" :dispatch="dispatched" :pid="pid" :compact="compact" /></template>
    <template #insert="{ item }"><WaitingCard :cid="thread.id" :pid="pid" :question="item.question" variant="soft" :lead-name="speaker ?? lead" /></template>
    <template #empty>
      <p v-if="!dispatched && !reading" class="py-10 text-center text-[13px] leading-6 text-muted-foreground">{{ $t("还没有对话。{who}的回复会出现在这里，你也可以直接给{who2}发消息。", { who, who2: who }) }}</p>
    </template>
    <template #after>
      <p v-if="reading" role="status" class="flex items-center gap-2 text-[13px] text-muted-foreground" data-lead-reading>
        <Spin v-if="!typing" color="#8A877F" :size="11" />
        {{ $t("{who}正在阅读任务…", { who }) }}
      </p>
      <ThreadDeliverables v-if="ended && !session" :pid="pid" :thread="thread" />
      <ReviewCard v-if="showReviewCard(thread)" :thread="thread" variant="soft" />
      <ProgressLine v-if="progress" :line="progress" />
      <TypingLine v-else-if="typing" :thread="thread" :session="session" />
    </template>
  </Chat>
</template>
