<script setup lang="ts">
/** 状态、目标、卡点（或正在做、结果、原因）、交付方式、所属里程碑，一行一件事。 */
import { computed } from "vue";
import { RouterLink } from "vue-router";
import { threads as threadActions } from "@/api/actions";
import { useAction } from "@/api/mutations";
import { keys, waitingKeys } from "@/api/queries";
import type { ThreadView } from "@/api/views";
import { useThreadLifecycle } from "@/components/app/threadLifecycle";
import { timeAgo } from "@/lib/utils";
import { planOf } from "../plan";
import { goalOf, milestoneOf, taskState, type TaskAction } from "./task";
import TaskDelivery from "./TaskDelivery.vue";
import TaskPill from "./TaskPill.vue";

const props = defineProps<{ pid: string; thread: ThreadView }>();
const emit = defineEmits<{ chat: [] }>();
const state = computed(() => taskState(props.thread));
const goal = computed(() => goalOf(props.thread));
const plan = computed(() => planOf(props.pid));
const milestone = computed(() => milestoneOf(props.pid, props.thread.no));
const life = useThreadLifecycle(() => props.thread);
const resume = useAction(() => threadActions.update(props.thread.id, { status: "running" }), {
  invalidate: () => [keys.threads(props.pid), keys.thread(props.thread.id), ...waitingKeys(props.pid)],
  success: `#${props.thread.no} 已继续`,
});
const ACT: Record<TaskAction["id"], () => void> = {
  reopen: () => void life.run("reopen"),
  unarchive: () => void life.run("unarchive"),
  resume: () => resume.mutate(),
  chat: () => emit("chat"),
};
const ROW = "grid grid-cols-[52px_minmax(0,1fr)] gap-x-3 text-sm leading-6";
</script>

<template>
  <dl class="flex flex-col gap-2" data-task-facts :data-phase="state.phase">
    <div :class="[ROW, 'items-center']">
      <dt class="text-muted-foreground">状态</dt>
      <dd class="flex flex-wrap items-center gap-x-2 gap-y-1">
        <TaskPill :state="state" />
        <span class="text-xs text-muted-foreground">{{ timeAgo(thread.last_activity_at ?? thread.updated_at) }}更新</span>
        <el-button v-if="state.action" size="small" class="!-my-1 !ml-0 !h-7" :loading="resume.isPending.value" :disabled="life.pending.value" data-task-action @click="ACT[state.action.id]()">{{ state.action.label }}</el-button>
      </dd>
    </div>
    <div v-if="goal" :class="ROW">
      <dt class="text-muted-foreground">目标</dt>
      <dd class="at-wrap">{{ goal }}</dd>
    </div>
    <div :class="ROW">
      <dt class="text-muted-foreground">{{ state.key }}</dt>
      <dd class="at-wrap">
        {{ state.text }}
        <span v-if="state.note" class="block text-[13px] leading-5 text-muted-foreground">{{ state.note }}</span>
      </dd>
    </div>
    <div :class="ROW">
      <dt class="text-muted-foreground">交付</dt>
      <dd><TaskDelivery :thread="thread" /></dd>
    </div>
    <div v-if="plan.state === 'ready'" :class="ROW">
      <dt class="text-muted-foreground">里程碑</dt>
      <dd class="min-w-0">
        <RouterLink v-if="milestone" :to="`/projects/${pid}?panel=milestones`" class="hover:underline" data-task-milestone>{{ milestone.title }}</RouterLink>
        <span v-else class="text-muted-foreground">没归到里程碑</span>
      </dd>
    </div>
  </dl>
</template>
