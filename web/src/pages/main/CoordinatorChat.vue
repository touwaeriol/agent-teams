<script setup lang="ts">
import { $t } from "@/i18n";
/**
 * The coordinator conversation, with the questions it asked drawn where they were asked. The
 * user's bubbles can be selected and forwarded to a thread (lib/forward), and ?msg=<id> scrolls
 * to that message (the link under a forwarded copy in a thread chat), ?card=<id> to a card.
 */
import { computed } from "vue";
import { useRoute } from "vue-router";
import { flattenMessages, useMessages, useQuestions } from "@/api/queries";
import type { CoordinatorView, QuestionView, ThreadView } from "@/api/views";
import Chat from "@/components/app/Chat.vue";
import ProgressLine from "@/components/app/ProgressLine.vue";
import WaitingCard from "@/components/app/cards/WaitingCard.vue";
import Loading from "@/components/common/Loading.vue";
import { TASK_CARD, useWaitingItems } from "@/design/work/waiting";
import WaitingCards from "@/design/work/WaitingCards.vue";
import { chatQuestions } from "@/lib/ask";
import { chatProgress } from "@/lib/chatProgress";
import { coordinatorShows } from "@/lib/chat";
import { isStreaming } from "@/lib/liveDeltas";
import { projectMessagePath } from "@/lib/contextAttrs";
import { isSelecting, selection, startSelecting, toggle } from "@/lib/forward";
import { useJumpQuery } from "@/lib/jump";

const props = defineProps<{ pid: string; coordinator?: CoordinatorView; threads: ThreadView[]; /** The thread open beside the chat: its cards are there, not here. */ beside?: number | null }>();
const emit = defineEmits<{ openThread: [no: number] }>();
const cid = computed(() => props.coordinator?.conversation_id);
const questions = useQuestions(cid);
const inserts = computed(() => (cid.value ? chatQuestions(questions.data.value).map((q: QuestionView) => ({ key: q.id, at: q.created_at, question: q })) : []));
/** Cards of the project's threads, all shown after the chat: answered here, each goes to its own thread. */
const waitingItems = useWaitingItems(() => props.pid);
const taskCount = computed(() => waitingItems.items.value.filter((i) => i.no !== null && i.no !== props.beside).length);
const selecting = computed(() => isSelecting(cid.value));
// Same query as the chat's (shared cache): what happens to the user's last message until the reply shows.
const messages = useMessages(cid);
const progress = computed(() => {
  const list = flattenMessages(messages.data.value);
  return chatProgress(list, props.coordinator?.employee, isStreaming(cid.value, list));
});

// ?msg=<id> and ?card=<id>: scroll there once the chat is loaded, then drop the query. With a
// thread open beside it (/threads/:no) ?msg= is the thread's message, so ThreadChat takes it.
const route = useRoute();
useJumpQuery(cid, { messages: () => !route.params.no });
</script>

<template>
  <Loading v-if="!coordinator" class="py-16" />
  <Chat
    v-else
    :cid="cid"
    :pid="pid"
    :threads="threads"
    :inserts="inserts"
    :filter="coordinatorShows"
    :message-url="(id) => projectMessagePath(pid, id)"
    speaker-color="#C8622A"
    forwardable
    :selecting="selecting"
    :selected-ids="selection.ids"
    @open-thread="(no) => emit('openThread', no)"
    @forward="(id) => startSelecting(cid!, id)"
    @toggle="toggle"
  >
    <template #insert="{ item }"><WaitingCard :cid="cid!" :pid="pid" :question="item.question" variant="soft" /></template>
    <template #after>
      <ProgressLine :line="progress" />
      <section v-if="taskCount && !selecting" class="flex flex-col gap-3" data-task-cards>
        <p class="flex items-center gap-3 text-xs text-muted-foreground"><span class="h-px flex-1 bg-border" />{{ taskCount }} 件任务里的事等你处理，答完直接送到那个任务的组长<span class="h-px flex-1 bg-border" /></p>
        <WaitingCards :pid="pid" tasks-only :except-no="beside" :anchor="TASK_CARD" />
      </section>
    </template>
    <template #empty>
      <div class="flex flex-col items-center gap-2 py-16 text-center">
        <p class="text-[15px] font-medium">{{ $t("和项目统筹说说要做什么") }}</p>
        <p class="max-w-md text-[13px] leading-6 text-muted-foreground">{{ $t("统筹只分派、不改代码：它会判断要做什么，开讨论串让组长带成员在仓库里完成，有结论回到这里告诉你。") }}</p>
      </div>
    </template>
  </Chat>
</template>
