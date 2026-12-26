<script setup lang="ts">
/** Compact progress bar docked above the lead chat when chat is expanded: title, status pill, blocker/doing, collapsible steps, and "看进展" to fold chat back. */
import { ChevronDown } from "lucide-vue-next";
import { computed } from "vue";
import type { ThreadView } from "@/api/views";
import PlanChecklist from "@/components/app/plan/PlanChecklist.vue";
import { useSingleColumn } from "@/components/shell/nav";
import { $t } from "@/i18n";
import { deliveryOf, taskState } from "./task";
import TaskPill from "./TaskPill.vue";
import TaskTitle from "./TaskTitle.vue";

const props = defineProps<{ thread: ThreadView; page?: boolean }>();
const emit = defineEmits<{ progress: [] }>();
const renaming = defineModel<boolean>("renaming", { default: false });
const open = defineModel<boolean>("open", { default: false });
const showAll = defineModel<boolean>("showAll", { default: false });
const phone = useSingleColumn();
const state = computed(() => taskState(props.thread));
const line = computed(() => (state.value.key === $t("正在做") && props.thread.main_tasks.length ? "" : state.value.text));
</script>

<template>
  <div class="hide-on-short-keyboard shrink-0 border-b bg-panel" data-task-brief>
    <div :class="['at-reading flex flex-col gap-1.5 px-5 py-2.5', page && 'page-sm:px-6']">
      <div class="flex min-w-0 items-center gap-2">
        <div v-if="!phone" class="flex min-w-0 flex-1"><TaskTitle v-model:renaming="renaming" :thread="thread" small /></div>
        <TaskPill :state="state" />
        <span v-if="phone" class="min-w-0 flex-1 truncate text-xs text-muted-foreground">{{ deliveryOf(thread)?.label }}</span>
        <button
          type="button"
          class="tap-area -mr-1.5 flex h-7 shrink-0 items-center gap-1 rounded-md px-1.5 text-[13px] text-muted-foreground hover:bg-raised hover:text-foreground"
          data-show-progress
          @click="emit('progress')"
        >
          {{ $t("看进展") }}<ChevronDown class="size-3.5" :stroke-width="1.8" />
        </button>
      </div>
      <p v-if="line" class="truncate text-[13px] leading-5 text-muted-foreground" :title="line">{{ state.key }}：{{ line }}</p>
      <PlanChecklist v-if="thread.main_tasks.length" v-model:open="open" v-model:show-all="showAll" :steps="thread.main_tasks" list-class="max-h-[min(36vh,260px)]" />
    </div>
  </div>
</template>
