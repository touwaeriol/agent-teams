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
import { coordinatorTrailingItems, TASK_CARD, useProjectWaitingItems } from "@/components/app/cards/waiting";
import WaitingCard from "@/components/app/cards/WaitingCard.vue";
import WaitingCards from "@/components/app/cards/WaitingCards.vue";
import Loading from "@/components/common/Loading.vue";
import { chatQuestions } from "@/lib/ask";
import { chatProgress } from "@/lib/chatProgress";
import { coordinatorShows } from "@/lib/chat";
import { isStreaming } from "@/lib/liveDeltas";
import { projectMessagePath } from "@/lib/contextAttrs";
import { isSelecting, selection, startSelecting, toggle } from "@/lib/forward";
import { useJumpQuery } from "@/lib/jump";

const props = withDefaults(defineProps<{ pid: string; coordinator?: CoordinatorView; threads: ThreadView[]; openThreadNo?: number | null }>(), {
  openThreadNo: null,
});
const emit = defineEmits<{ openThread: [no: number] }>();
const cid = computed(() => props.coordinator?.conversation_id);
const questions = useQuestions(cid);
const inserts = computed(() => (cid.value ? chatQuestions(questions.data.value).map((q: QuestionView) => ({ key: q.id, at: q.created_at, question: q })) : []));
// Tasks' waiting cards gather at the end of coordinator chat (answers go straight to the originating task),
// excluding whichever task is already open beside it in the right panel so a card never appears twice on screen.
const { items: waitingItems } = useProjectWaitingItems(() => props.pid);
const trailingItems = computed(() => coordinatorTrailingItems(waitingItems.value, props.openThreadNo));
const trailingAllFromTasks = computed(() => trailingItems.value.every((i) => i.thread_no !== null));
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
      <section v-if="trailingItems.length && !selecting" class="flex flex-col gap-3" data-task-cards>
        <p class="flex items-center gap-3 text-xs text-muted-foreground">
          <span class="h-px flex-1 bg-border" />
          {{
            trailingAllFromTasks
              ? $t("{n} 件任务里的事等你处理，答完直接送到那个任务的组长", { n: trailingItems.length })
              : $t("{n} 件事等你处理", { n: trailingItems.length })
          }}
          <span class="h-px flex-1 bg-border" />
        </p>
        <WaitingCards :items="trailingItems" :threads="threads" :anchor="TASK_CARD" :heading="false" />
      </section>
    </template>
    <template #empty>
      <div class="flex flex-col items-center gap-2 py-16 text-center">
        <p class="text-[15px] font-medium">{{ $t("和项目统筹说说要做什么") }}</p>
        <p class="max-w-md text-[13px] leading-6 text-muted-foreground">{{ $t("统筹只分派、不改代码：它会判断要做什么，开任务让组长带成员在仓库里完成，有结论回到这里告诉你。") }}</p>
      </div>
    </template>
  </Chat>
</template>
