<script setup lang="ts">
// Cross-block placeholder for C's WaitingCards.vue: lists open questions, approvals, and PR reviews
// waiting on the user. When `collapsed` is true, each item renders as one compact row and expands
// in place to answer directly without leaving the page.
import { ChevronDown, ChevronRight } from "lucide-vue-next";
import { computed, ref } from "vue";
import { RouterLink } from "vue-router";
import { useOverview, useProject, useThreads, useWaiting } from "@/api/queries";
import type { ProjectView, QuestionView, ThreadView } from "@/api/views";
import ReviewCard from "@/components/app/cards/ReviewCard.vue";
import WaitingCard from "@/components/app/cards/WaitingCard.vue";
import { inboxItems, type InboxItem } from "@/lib/inbox";
import { approvalCommand } from "@/lib/present";

const props = defineProps<{
  pid: string;
  collapsed?: boolean;
  threadNo?: number;
}>();

const project = useProject(() => props.pid);
const overview = useOverview(() => props.pid);
const waiting = useWaiting(() => props.pid);
const threads = useThreads(() => props.pid);

const proj = computed<ProjectView | undefined>(() => project.data.value ?? overview.data.value?.project);
const rawWaiting = computed(() => waiting.data.value ?? overview.data.value?.waiting);
const threadMap = computed(() => {
  const list = threads.data.value ?? overview.data.value?.threads ?? [];
  return new Map<number, ThreadView>(list.map((t) => [t.no, t]));
});

const items = computed<InboxItem[]>(() => {
  if (!proj.value) return [];
  const all = inboxItems([{ project: proj.value, waiting: rawWaiting.value }]);
  if (props.threadNo === undefined) return all;
  return all.filter((i) => (i.kind === "question" ? i.question.thread_no === props.threadNo : i.thread.no === props.threadNo));
});

const expandedKey = ref<string | null>(null);
function toggle(key: string) {
  expandedKey.value = expandedKey.value === key ? null : key;
}

function rowTitle(item: InboxItem): string {
  if (item.kind === "review") {
    return item.thread.pr_number ? `PR #${item.thread.pr_number} ${item.thread.title}，等你验收` : `${item.thread.title}，等你验收`;
  }
  const q = item.question;
  return q.kind === "approval" ? `请求执行：${approvalCommand(q)}` : q.text;
}

function rowSource(item: InboxItem): string {
  if (item.kind === "review") return `#${item.thread.no} ${item.thread.title} · 等你验收`;
  const q: QuestionView = item.question;
  if (!q.thread_no) return q.kind === "approval" ? "统筹 · 权限请求" : "统筹提问";
  const kind = q.kind === "approval" ? "权限请求" : q.asker.startsWith("lead-") || q.asker === "lead" ? "组长提问" : `${q.asker} 提问`;
  const t = threadMap.value.get(q.thread_no);
  return t ? `#${q.thread_no} ${t.title} · ${kind}` : `#${q.thread_no} · ${kind}`;
}
</script>

<template>
  <section v-if="items.length > 0" class="flex flex-col gap-2" data-waiting-cards>
    <div class="flex items-center gap-2">
      <h2 class="text-[14px] font-semibold">等你处理</h2>
      <span class="inline-flex h-[18px] min-w-[18px] items-center justify-center rounded-full bg-[#C2570C] px-1.5 text-[11px] font-semibold text-white">
        {{ items.length }}
      </span>
    </div>
    <div v-if="collapsed" class="divide-y rounded-xl border bg-panel">
      <div v-for="item in items" :key="item.key" class="flex flex-col">
        <button
          v-if="expandedKey !== item.key"
          type="button"
          class="flex w-full items-center gap-2.5 px-3.5 py-2.5 text-left transition-colors hover:bg-raised/60 first:rounded-t-xl last:rounded-b-xl"
          :aria-expanded="false"
          @click="toggle(item.key)"
        >
          <span class="size-2 shrink-0 rounded-full bg-[#C2570C]" aria-hidden="true" />
          <span class="flex min-w-0 flex-1 flex-col gap-0.5">
            <span class="truncate text-[13.5px] font-medium text-foreground">{{ rowTitle(item) }}</span>
            <span class="truncate text-xs text-muted-foreground">{{ rowSource(item) }}</span>
          </span>
          <ChevronRight class="size-4 shrink-0 text-muted-foreground" :stroke-width="1.8" />
        </button>
        <div v-else class="flex flex-col gap-2 p-3">
          <div class="flex items-center justify-between gap-2">
            <RouterLink
              v-if="item.kind === 'review' || item.question.thread_no"
              :to="`/projects/${pid}/threads/${item.kind === 'review' ? item.thread.no : item.question.thread_no}`"
              class="truncate text-xs text-muted-foreground hover:text-foreground hover:underline"
            >
              {{ rowSource(item) }}
            </RouterLink>
            <span v-else class="truncate text-xs text-muted-foreground">{{ rowSource(item) }}</span>
            <button
              type="button"
              aria-label="收起"
              class="flex size-7 shrink-0 items-center justify-center rounded-md text-muted-foreground hover:bg-raised hover:text-foreground"
              @click="toggle(item.key)"
            >
              <ChevronDown class="size-4" :stroke-width="1.8" />
            </button>
          </div>
          <WaitingCard v-if="item.kind === 'question'" :cid="item.question.conversation_id || 'c0'" :pid="pid" :question="item.question" variant="soft" />
          <ReviewCard v-else :thread="item.thread" variant="soft" />
        </div>
      </div>
    </div>
    <div v-else class="flex flex-col gap-2.5">
      <template v-for="item in items" :key="item.key">
        <WaitingCard v-if="item.kind === 'question'" :cid="item.question.conversation_id || 'c0'" :pid="pid" :question="item.question" variant="soft" />
        <ReviewCard v-else :thread="item.thread" variant="soft" />
      </template>
    </div>
  </section>
</template>
