<script setup lang="ts">
/** Status, one-line goal, blocker/doing/result/reason, delivery rule, and milestone — one fact per row. */
import { computed } from "vue";
import { RouterLink, useRouter } from "vue-router";
import { threads as threadActions } from "@/api/actions";
import { useAction } from "@/api/mutations";
import { keys, useMilestones, useProject, waitingKeys } from "@/api/queries";
import type { ThreadView } from "@/api/views";
import Markdown from "@/components/Markdown.vue";
import { useThreadLifecycle } from "@/components/app/threadLifecycle";
import { $t } from "@/i18n";
import { questionAnchor } from "@/lib/jump";
import { timeAgo } from "@/lib/utils";
import { deliveryOf, goalOf, milestoneOf, taskState, type TaskAction } from "./task";
import TaskDelivery from "./TaskDelivery.vue";
import TaskPill from "./TaskPill.vue";

const props = defineProps<{ pid: string; thread: ThreadView; anchorId?: string }>();
const emit = defineEmits<{ chat: [] }>();
const state = computed(() => taskState(props.thread));
const delivery = computed(() => deliveryOf(props.thread));
const goal = computed(() => goalOf(props.thread));
const project = useProject(() => props.pid);
const milestones = useMilestones(() => props.pid);
const milestonesReady = computed(() => (milestones.data.value?.state ?? project.data.value?.milestones?.state) === "ready");
const milestone = computed(() => milestoneOf(props.thread, milestones.data.value));
const router = useRouter();
const life = useThreadLifecycle(() => props.thread);
const resume = useAction(() => threadActions.update(props.thread.id, { status: "running" }), {
  invalidate: () => [keys.threads(props.pid), keys.thread(props.thread.id), ...waitingKeys(props.pid)],
  success: () => $t("#{no} 已继续", { no: props.thread.no }),
});
const ACT: Record<TaskAction["id"], () => void> = {
  reopen: () => void life.run("reopen"),
  unarchive: () => void life.run("unarchive"),
  resume: () => resume.mutate(),
  chat: () => emit("chat"),
  nodes: () => void router.push("/settings/nodes"),
};
/** Every row in the list's one grid, so the label column is as wide as the widest label (52px at least: Chinese labels are shorter). */
const ROW = "contents";
</script>

<template>
  <dl :id="anchorId ? questionAnchor(anchorId) : undefined" class="grid grid-cols-[minmax(52px,max-content)_minmax(0,1fr)] gap-x-3 gap-y-2 text-sm leading-6" data-task-facts :data-phase="state.phase">
    <div :class="ROW">
      <dt class="self-center text-muted-foreground">{{ $t("状态") }}</dt>
      <dd class="flex flex-wrap items-center gap-x-2 gap-y-1 self-center">
        <TaskPill :state="state" />
        <span class="text-xs text-muted-foreground">{{ $t("{t}更新", { t: timeAgo(thread.status_since ?? thread.last_activity_at ?? thread.updated_at) }) }}</span>
        <el-button v-if="state.action" size="small" class="!-my-1 !ml-0 !h-7" :loading="resume.isPending.value" :disabled="life.pending.value" data-task-action @click="ACT[state.action.id]()">
          {{ state.action.label }}
        </el-button>
      </dd>
    </div>
    <div v-if="goal" :class="ROW">
      <dt class="text-muted-foreground">{{ $t("目标") }}</dt>
      <dd class="at-wrap">{{ goal }}</dd>
    </div>
    <div :class="ROW">
      <dt class="text-muted-foreground">{{ state.key }}</dt>
      <dd class="at-wrap">
        <Markdown v-if="state.markdown" :source="state.markdown" />
        <template v-else>{{ state.text }}</template>
        <span v-if="state.note" class="block text-[13px] leading-5 text-muted-foreground">{{ state.note }}</span>
      </dd>
    </div>
    <div v-if="delivery" :class="ROW" data-task-delivery>
      <dt class="text-muted-foreground">{{ $t("交付") }}</dt>
      <dd><TaskDelivery :thread="thread" :info="delivery" /></dd>
    </div>
    <div v-if="milestonesReady" :class="ROW">
      <dt class="text-muted-foreground">{{ $t("里程碑") }}</dt>
      <dd class="min-w-0">
        <RouterLink v-if="milestone" :to="`/projects/${pid}?panel=milestones`" class="hover:underline" data-task-milestone>{{ milestone.title }}</RouterLink>
        <span v-else class="text-muted-foreground">{{ $t("没归到里程碑") }}</span>
      </dd>
    </div>
  </dl>
</template>
