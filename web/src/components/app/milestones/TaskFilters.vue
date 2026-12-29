<script setup lang="ts">
// The filter chips over the tasks, each with how many it keeps; one line that scrolls sideways on phones.
import { $t } from "@/i18n";
import { computed } from "vue";
import type { ThreadView } from "@/api/views";
import { cn } from "@/lib/utils";
import { filterTasks, TASK_FILTERS, type TaskFilter } from "./milestones";

/** `totals`: how many there are, more than `threads` when the page left older finished ones out. `archived`: how many are archived; they are not among `threads`, and their chip shows only when there are some. */
const props = defineProps<{ threads: ThreadView[]; totals: { all: number; done: number }; archived?: number }>();
const model = defineModel<TaskFilter>({ required: true });
function countOf(id: TaskFilter): number {
  if (id === "all" || id === "done") return props.totals[id];
  return id === "archived" ? (props.archived ?? 0) : filterTasks(props.threads, id).length;
}
const chips = computed(() =>
  TASK_FILTERS.map((f) => ({ ...f, n: countOf(f.id) })).filter((f) => f.id !== "archived" || f.n > 0 || model.value === "archived"),
);
const CHIP = "inline-flex h-[26px] shrink-0 items-center rounded-full border px-2.5 text-xs transition-colors single:h-6 single:px-2 single:text-[11.5px]";
const look = (on: boolean) => (on ? "border-foreground bg-foreground font-medium text-background" : "bg-panel text-muted-foreground hover:bg-raised hover:text-foreground");
</script>

<template>
  <div role="group" :aria-label="$t('按状态筛选')" class="scroll-thin flex flex-wrap gap-1 single:-mx-4 single:flex-nowrap single:overflow-x-auto single:px-4 single:[scrollbar-width:none] single:[&::-webkit-scrollbar]:hidden" data-task-filters>
    <button v-for="f in chips" :key="f.id" type="button" :aria-pressed="model === f.id" :class="cn('tap-area', CHIP, look(model === f.id))" @click="model = f.id">
      {{ f.label }} {{ f.n }}
    </button>
  </div>
</template>
