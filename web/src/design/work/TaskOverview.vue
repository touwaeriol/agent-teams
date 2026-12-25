<script setup lang="ts">
/** 任务页的正文（聊天收起时）：标题、几行要点、等你处理的卡片、步骤、交付物和 PR、执行过程。“和组长直接说”在它下面。 */
import { computed } from "vue";
import type { ThreadView } from "@/api/views";
import PlanChecklist from "@/components/app/plan/PlanChecklist.vue";
import type { ThreadViewId } from "@/components/app/threadMenu";
import { mainProgress } from "@/lib/threadList";
import TaskFacts from "./TaskFacts.vue";
import TaskResults from "./TaskResults.vue";
import TaskRuns from "./TaskRuns.vue";
import TaskTitle from "./TaskTitle.vue";
import { taskState } from "./task";
import WaitingCards from "./WaitingCards.vue";

const props = defineProps<{ pid: string; thread: ThreadView; page?: boolean }>();
const emit = defineEmits<{ view: [view: ThreadViewId]; chat: [] }>();
const renaming = defineModel<boolean>("renaming", { default: false });
const showAll = defineModel<boolean>("showAll", { default: false });
const progress = computed(() => mainProgress(props.thread));
const waits = computed(() => ["asking", "acceptance"].includes(taskState(props.thread).phase));
const planning = computed(() => ["queued", "running", "waiting", "paused"].includes(props.thread.status));
</script>

<template>
  <div class="scroll-thin min-h-0 flex-1 overflow-y-auto overflow-x-hidden overscroll-y-contain" data-task-overview>
    <div :class="['at-reading flex flex-col gap-6 px-5 pb-8 pt-4', page && 'page-sm:px-6 page-sm:pt-7']" style="--at-reading-width: 760px">
      <div class="flex flex-col gap-3">
        <TaskTitle v-model:renaming="renaming" :thread="thread" />
        <TaskFacts :pid="pid" :thread="thread" @chat="emit('chat')" />
      </div>
      <section v-if="waits || thread.counts.waiting > 0" class="flex flex-col gap-2">
        <h2 class="text-[13px] font-medium text-warn">等你处理</h2>
        <WaitingCards :pid="pid" :thread-no="thread.no" :thread="thread" />
      </section>
      <section v-if="thread.main_tasks.length || progress || planning" class="flex flex-col gap-2" data-task-steps>
        <h2 class="flex items-baseline gap-2 text-[13px] font-medium text-muted-foreground">步骤<span v-if="progress" class="text-xs font-normal tabular-nums">{{ progress.label }}</span></h2>
        <PlanChecklist v-if="thread.main_tasks.length" v-model:show-all="showAll" :steps="thread.main_tasks" :collapsible="false" />
        <p v-else class="rounded-xl border bg-panel px-3.5 py-3 text-[13px] text-muted-foreground">{{ progress ? `完成 ${progress.label} 步` : "组长读完任务后会把步骤列在这里" }}</p>
      </section>
      <TaskResults :pid="pid" :thread="thread" @all="emit('view', 'deliverables')" />
      <TaskRuns :pid="pid" :thread="thread" @view="(v) => emit('view', v)" />
    </div>
  </div>
</template>
