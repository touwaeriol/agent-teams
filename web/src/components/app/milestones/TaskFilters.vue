<script setup lang="ts">
// The filter chips over the tasks, each with how many it keeps; one line that scrolls sideways on phones.
import { $t } from "@/i18n";
import { computed } from "vue";
import type { ThreadView } from "@/api/views";
import { cn } from "@/lib/utils";
import { filterTasks, TASK_FILTERS, type TaskFilter } from "./milestones";

/** `archived`: how many are archived; they are not among `threads`, and their chip shows only when there are some. */
const props = defineProps<{ threads: ThreadView[]; archived?: number }>();
const model = defineModel<TaskFilter>({ required: true });
const chips = computed(() =>
  TASK_FILTERS.map((f) => ({ ...f, n: f.id === "archived" ? (props.archived ?? 0) : filterTasks(props.threads, f.id).length })).filter((f) => f.id !== "archived" || f.n > 0 || model.value === "archived"),
);
const CHIP = "inline-flex h-[26px] shrink-0 items-center rounded-full border px-2.5 text-xs transition-colors";
const look = (on: boolean) => (on ? "border-foreground bg-foreground font-medium text-background" : "bg-panel text-muted-foreground hover:bg-raised hover:text-foreground");
</script>

<template>
  <div role="group" :aria-label="$t('按状态筛选')" class="scroll-thin flex flex-wrap gap-1 single:-mx-4 single:flex-nowrap single:gap-1.5 single:overflow-x-auto single:px-4" data-task-filters>
    <button v-for="f in chips" :key="f.id" type="button" :aria-pressed="model === f.id" :class="cn('tap-area', CHIP, look(model === f.id))" @click="model = f.id">
      {{ f.label }} {{ f.n }}
    </button>
  </div>
</template>
