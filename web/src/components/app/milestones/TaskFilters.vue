<script setup lang="ts">
// The filter chips over the tasks, each with how many it keeps; one line that scrolls sideways on phones, to the
// edges of the page or of the sheet it is in (`compact`). The sheet is outside [data-single]: no `single:` here.
import { $t } from "@/i18n";
import { computed } from "vue";
import type { ThreadView } from "@/api/views";
import { useSingleColumn } from "@/components/shell/nav";
import { cn } from "@/lib/utils";
import { filterTasks, TASK_FILTERS, type TaskFilter } from "./milestones";

/** `totals`: how many there are, more than `threads` when the page left older finished ones out. `archived`: how many are archived; they are not among `threads`, and their chip shows only when there are some. */
const props = defineProps<{ threads: ThreadView[]; totals: { all: number; done: number }; archived?: number; compact?: boolean }>();
const single = useSingleColumn();
const model = defineModel<TaskFilter>({ required: true });
function countOf(id: TaskFilter): number {
  if (id === "all" || id === "done") return props.totals[id];
  return id === "archived" ? (props.archived ?? 0) : filterTasks(props.threads, id).length;
}
const chips = computed(() =>
  TASK_FILTERS.map((f) => ({ ...f, n: countOf(f.id) })).filter((f) => f.id !== "archived" || f.n > 0 || model.value === "archived"),
);
const CHIP = "inline-flex shrink-0 items-center rounded-full border transition-colors";
const size = computed(() => (single.value ? "h-6 px-2 text-[11.5px]" : "h-[26px] px-2.5 text-xs"));
const ONE_LINE = "flex-nowrap overflow-x-auto [scrollbar-width:none] [&::-webkit-scrollbar]:hidden";
const row = computed(() => {
  if (!single.value) return "flex-wrap";
  return [ONE_LINE, props.compact ? "-mx-3.5 w-[calc(100%+1.75rem)] px-3.5" : "-mx-4 w-[calc(100%+2rem)] px-4"];
});
const look = (on: boolean) => (on ? "border-foreground bg-foreground font-medium text-background" : "bg-panel text-muted-foreground hover:bg-raised hover:text-foreground");
</script>

<template>
  <div role="group" :aria-label="$t('按状态筛选')" :class="cn('flex gap-1', row)" data-task-filters>
    <button v-for="f in chips" :key="f.id" type="button" :aria-pressed="model === f.id" :class="cn('tap-area', CHIP, size, look(model === f.id))" @click="model = f.id">
      {{ f.label }} {{ f.n }}
    </button>
  </div>
</template>
