<script setup lang="ts">
// What the rows of a task list open, once per list: the menu at the pointer (one task's or the picked ones'), the
// question before a batch that stops work, 验收通过, and the bar of the picked tasks.
import { $t } from "@/i18n";
import { computed, shallowRef, watch } from "vue";
import AcceptConfirm from "@/components/app/AcceptConfirm.vue";
import type { BatchAction, BatchConfirm, BatchPlan } from "@/components/app/threadBatch";
import ThreadMenu from "@/components/app/ThreadMenu.vue";
import ConfirmAction from "@/components/common/ConfirmAction.vue";
import PointMenu from "@/components/common/PointMenu.vue";
import BatchMenuItems from "./BatchMenuItems.vue";
import TaskSelectionBar from "./TaskSelectionBar.vue";
import { useTaskList } from "./useTaskList";

const list = useTaskList();
/** The task as it is now (it may have changed since the menu opened). */
const task = computed(() => {
  const t = list.menu.value?.task;
  return t && (list.known.value.get(t.no) ?? t);
});
function onBatch(command: string) {
  if (command === "copy") return void list.copyLinks(list.picked.value);
  if (command === "all") return void list.pickAll();
  list.act(command as BatchAction, list.picked.value);
}

/** Kept while the dialog closes, so its words do not vanish first. */
const asked = shallowRef<{ plan: BatchPlan; text: BatchConfirm } | null>(null);
watch(list.asking, (a) => a && (asked.value = a));
const asking = computed({ get: () => list.asking.value !== null, set: (on: boolean) => on || (list.asking.value = null) });
</script>

<template>
  <ThreadMenu v-if="task" :key="task.id" row :thread="task" :at="list.menu.value!.at" :selectable="list.selectable() && !list.isPicked(task.no)" v-on="list.menuOn(task)" />
  <PointMenu v-else-if="list.menu.value" :at="list.menu.value.at" :label="$t('批量操作')" popper-class="w-64" @command="onBatch">
    <template #menu><BatchMenuItems /></template>
  </PointMenu>
  <ConfirmAction v-if="asked" v-model:open="asking" variant="primary" :title="asked.text.title" :description="asked.text.description" :confirm-label="asked.text.confirmLabel" @confirm="list.run(asked.plan)" />
  <AcceptConfirm v-model="list.accepting.value" />
  <TaskSelectionBar v-if="list.picking.value" />
</template>
