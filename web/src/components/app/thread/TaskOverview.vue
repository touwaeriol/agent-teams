<script setup lang="ts">
/** Task detail body while chat is folded: title, facts, waiting cards, steps, deliverables & PRs, and execution runs. */
import { computed } from "vue";
import type { ThreadView } from "@/api/views";
import { threadFactsAnchorId, threadWaitingItems, useProjectWaitingItems } from "@/components/app/cards/waiting";
import WaitingCards from "@/components/app/cards/WaitingCards.vue";
import BrowserEntry from "@/components/browser/BrowserEntry.vue";
import PlanChecklist from "@/components/app/plan/PlanChecklist.vue";
import type { ThreadViewId } from "@/components/app/threadMenu";
import { $t } from "@/i18n";
import { mainProgress } from "@/lib/threadList";
import TaskFacts from "./TaskFacts.vue";
import TaskResults from "./TaskResults.vue";
import TaskRuns from "./TaskRuns.vue";
import TaskTitle from "./TaskTitle.vue";

const props = defineProps<{ pid: string; thread: ThreadView; page?: boolean }>();
const emit = defineEmits<{ view: [view: ThreadViewId]; chat: [] }>();
const renaming = defineModel<boolean>("renaming", { default: false });
const showAll = defineModel<boolean>("showAll", { default: false });
const progress = computed(() => mainProgress(props.thread));
const { items: projectWaiting } = useProjectWaitingItems(() => props.pid);
const waitingItems = computed(() => threadWaitingItems(projectWaiting.value, props.thread));
const factsAnchor = computed(() => threadFactsAnchorId(projectWaiting.value, props.thread.no));
const planning = computed(() => ["queued", "running", "waiting", "paused"].includes(props.thread.status));
</script>

<template>
  <div class="scroll-thin min-h-0 flex-1 overflow-y-auto overflow-x-hidden overscroll-y-contain" data-task-overview>
    <div :class="['at-reading flex flex-col gap-6 px-5 pb-8 pt-4', page && 'page-sm:px-6 page-sm:pt-7']" style="--at-reading-width: 760px">
      <div class="flex flex-col gap-3">
        <TaskTitle v-model:renaming="renaming" :thread="thread" />
        <TaskFacts :pid="pid" :thread="thread" :anchor-id="factsAnchor" @chat="emit('chat')" />
      </div>
      <section v-if="waitingItems.length" class="flex flex-col gap-2">
        <h2 class="text-[13px] font-medium text-warn">{{ $t("等你处理") }}</h2>
        <WaitingCards :items="waitingItems" :thread="thread" hide-source :heading="false" />
      </section>
      <section v-if="thread.main_tasks.length || progress || planning" class="flex flex-col gap-2" data-task-steps>
        <h2 class="flex items-baseline gap-2 text-[13px] font-medium text-muted-foreground">
          {{ $t("步骤") }}<span v-if="progress" class="text-xs font-normal tabular-nums">{{ progress.label }}</span>
        </h2>
        <PlanChecklist v-if="thread.main_tasks.length" v-model:show-all="showAll" :steps="thread.main_tasks" :collapsible="false" />
        <p v-else class="rounded-xl border bg-panel px-3.5 py-3 text-[13px] text-muted-foreground">
          {{ progress ? $t("这个任务没有留下步骤明细") : $t("组长读完任务后会把步骤列在这里") }}
        </p>
      </section>
      <BrowserEntry :cid="thread.id" :pid="pid" place="page" />
      <TaskResults :pid="pid" :thread="thread" @all="emit('view', 'deliverables')" />
      <TaskRuns :pid="pid" :thread="thread" @view="(v) => emit('view', v)" />
    </div>
  </div>
</template>
