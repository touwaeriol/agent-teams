<script setup lang="ts" generic="I extends { key: string; at: string }">
// The conversation column: messages (newest at the bottom, older pages on demand), chips for
// threads the speaker opened, chat cards (todos, plan, artifact, 会话已恢复), cards inserted
// where they were asked (`inserts` + the `insert` slot), and scrolling that follows new
// messages and comes back to where you were. Used by the coordinator chat and the thread panel.
import { $t } from "@/i18n";
import { computed, ref, watch } from "vue";
import { pendingOf, prunePending, withPending } from "@/api/pending";
import { flattenMessages, useMessages } from "@/api/queries";
import type { MessageView, ThreadView } from "@/api/views";
import Loading from "@/components/common/Loading.vue";
import { chatBlocks, interleave } from "@/lib/chat";
import { loadingOlder, questionAnchor } from "@/lib/jump";
import { draftsOf, withDrafts } from "@/lib/liveDeltas";
import { cn } from "@/lib/utils";
import ChatBlockView from "./ChatBlockView.vue";
import Spin from "./Spin.vue";
import { useChatScroll } from "./useChatScroll";

const props = withDefaults(
  defineProps<{
    cid: string | undefined;
    threads?: ThreadView[];
    speakerColor?: string;
    /** Name shown over every speaker turn instead of its author (a session's employee). */
    speakerName?: string;
    compact?: boolean;
    /** Messages to show (default: all). */
    filter?: (m: MessageView) => boolean;
    /** Messages to show, chosen from the whole list in order (applied after filter). */
    select?: (messages: MessageView[]) => MessageView[];
    /** Cards drawn between the messages at the time they were asked (rendered by the `insert` slot); key = question id (anchor q-<id>). */
    inserts?: I[];
    /** Project id, for links from cards (deliverables). */
    pid?: string;
    /** Optional site path for a confirmed message (`?msg=` in the project chat). */
    messageUrl?: (id: number | string) => string;
    /** The user's bubbles can be forwarded to a thread (project chat). */
    forwardable?: boolean;
    /** Selecting messages to forward: the chosen ids. */
    selecting?: boolean;
    selectedIds?: number[];
  }>(),
  { threads: () => [], speakerColor: "#C8622A", speakerName: undefined, inserts: () => [], pid: "", filter: undefined, select: undefined, selectedIds: () => [] },
);
const emit = defineEmits<{ openThread: [no: number]; forward: [id: number]; toggle: [id: number] }>();
defineSlots<{ insert(p: { item: I }): unknown; empty(): unknown; before(): unknown; after(): unknown }>();

const query = useMessages(() => props.cid);
const messages = computed(() => {
  // The user's own messages show at once, before the server confirms them (api/pending.ts).
  const all = withPending(flattenMessages(query.data.value), pendingOf(props.cid));
  const shown = props.filter ? all.filter(props.filter) : all;
  const selected = props.select ? props.select(shown) : shown;
  // The coordinator's / lead's words still being written, drawn last until their message arrives (lib/liveDeltas.ts).
  return withDrafts(selected, draftsOf(props.cid));
});
// A send delivered before the messages had loaded is drawn from api/pending.ts until they hold it.
watch(
  () => query.data.value,
  (data) => prunePending(props.cid, flattenMessages(data)),
);
// A card older than the oldest loaded message belongs to an older page: drawn once that page loads (a jump to it pages back).
const inserts = computed(() => {
  // The oldest loaded message before any filter: a thread chat hides its opening notes (threadChat), the page still holds them.
  const first = flattenMessages(query.data.value)[0]?.created_at;
  const from = query.hasNextPage.value && first ? Date.parse(first) : -Infinity;
  return props.inserts.filter((i) => Date.parse(i.at) >= from).map((i) => ({ key: i.key, at: i.at, node: i }));
});
const items = computed(() => interleave(chatBlocks(messages.value), inserts.value));
const end = ref<HTMLElement | null>(null);
/** A jump loading older pages (lib/jump.ts): shown instead of 更早的消息. */
const older = computed(() => loadingOlder(props.cid));
// A growing draft (its last message's length) scrolls on like a new message.
const tail = computed(() => messages.value.at(-1)?.content.length ?? 0);
useChatScroll(() => props.cid, end, () => messages.value.length + props.inserts.length + tail.value, () => !query.isLoading.value);
</script>

<template>
  <Loading v-if="query.isLoading.value" class="py-16" />
  <div v-else :class="cn('at-wrap flex min-w-0 flex-col', compact ? 'gap-[18px]' : 'gap-7')">
    <p v-if="older" role="status" class="flex items-center gap-2 self-center rounded-full bg-raised px-3 py-1 text-xs text-muted-foreground" data-loading-older>
      <Spin color="#8A877F" :size="11" />
      {{ older.total ? $t("正在加载更早的消息 {k}/{n} 页", { k: older.page, n: older.total }) : $t("正在加载更早的消息（第 {k} 页）", { k: older.page }) }}
    </p>
    <button v-else-if="query.hasNextPage.value" type="button" class="self-center text-xs text-muted-foreground hover:text-foreground" @click="query.fetchNextPage()">
      {{ query.isFetchingNextPage.value ? $t("加载中…") : $t("更早的消息") }}
    </button>
    <!-- What came before the first message (a thread's brief): only once the oldest page is loaded. -->
    <slot v-if="!query.hasNextPage.value" name="before" />
    <slot v-if="items.length === 0" name="empty" />
    <template v-for="it in items" :key="it.kind === 'block' ? it.block.message.id : it.key">
      <ChatBlockView
        v-if="it.kind === 'block'"
        :block="it.block"
        :threads="threads"
        :speaker-color="speakerColor"
        :speaker-name="speakerName"
        :compact="compact"
        :pid="pid"
        :cid="cid"
        :message-url="messageUrl"
        :forwardable="forwardable"
        :selecting="selecting && it.block.kind === 'user' && !it.block.message.local"
        :selected="selectedIds.includes(Number(it.block.message.id))"
        @open-thread="(no) => emit('openThread', no)"
        @forward="(id) => emit('forward', id)"
        @toggle="(id) => emit('toggle', id)"
      />
      <div v-else :id="questionAnchor(it.key)"><slot name="insert" :item="it.node as I" /></div>
    </template>
    <slot name="after" />
    <div ref="end" />
  </div>
</template>
