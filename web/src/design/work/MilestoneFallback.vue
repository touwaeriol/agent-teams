<script setup lang="ts">
/** 占位：里程碑列表（正式的在 design/home/MilestoneList.vue，接口一致）。 */
import { Check, ChevronDown } from "lucide-vue-next";
import { computed, reactive } from "vue";
import type { ThreadView } from "@/api/views";
import { planOf } from "../plan";
import { TONE_TEXT, taskState } from "./task";

const props = defineProps<{ pid: string; threads: ThreadView[]; compact?: boolean }>();
const emit = defineEmits<{ open: [no: number]; edit: [] }>();
const plan = computed(() => planOf(props.pid));
const groups = computed(() => {
  const by = new Map(props.threads.map((t) => [t.no, t]));
  const used = new Set(plan.value.milestones.flatMap((m) => m.threads));
  const list = plan.value.milestones.map((m) => ({ ...m, items: m.threads.flatMap((no) => by.get(no) ?? []) }));
  const loose = props.threads.filter((t) => !used.has(t.no) && t.status !== "archived");
  return loose.length ? [...list, { id: "none", title: "没归到里程碑的任务", done_when: "", status: "none", done_at: undefined, threads: [], items: loose }] : list;
});
const toggled = reactive<Record<string, boolean>>({});
const isOpen = (g: { id: string; status: string }) => toggled[g.id] ?? g.status === "active";
const doneCount = (items: ThreadView[]) => items.filter((t) => t.status === "done").length;
</script>

<template>
  <div class="flex flex-col gap-1">
    <div v-for="g in groups" :key="g.id" class="border-b pb-1 last:border-b-0">
      <button type="button" class="flex w-full items-start gap-2.5 rounded-lg px-1 py-2.5 text-left hover:bg-raised/50" :aria-expanded="isOpen(g)" @click="toggled[g.id] = !isOpen(g)">
        <span :class="['mt-0.5 flex size-4 shrink-0 items-center justify-center rounded-full border-2', g.status === 'done' ? 'border-ok bg-ok text-panel' : g.status === 'active' ? 'border-info' : 'border-dashed border-input']">
          <Check v-if="g.status === 'done'" class="size-2.5" :stroke-width="3.5" />
        </span>
        <span class="min-w-0 flex-1">
          <span class="block text-sm font-medium leading-5">{{ g.title }}</span>
          <span v-if="g.done_when" class="block text-xs leading-5 text-muted-foreground">{{ g.done_when }}</span>
        </span>
        <span class="shrink-0 text-xs leading-5 text-muted-foreground">{{ g.status === "done" ? g.done_at : `${doneCount(g.items)}/${g.items.length} 个任务` }}</span>
        <ChevronDown :class="['mt-0.5 size-4 shrink-0 text-muted-foreground transition-transform', isOpen(g) || '-rotate-90']" :stroke-width="1.8" />
      </button>
      <div v-if="isOpen(g)" class="flex flex-col pb-1 pl-[26px]">
        <button v-for="t in g.items" :key="t.id" type="button" class="flex flex-col gap-0.5 rounded-lg px-2 py-2 text-left hover:bg-raised/50" @click="emit('open', t.no)">
          <span class="flex items-baseline gap-2">
            <span class="min-w-0 flex-1 truncate text-[13px] font-medium">#{{ t.no }} {{ t.title }}</span>
            <span :class="['shrink-0 text-xs', TONE_TEXT[taskState(t).tone]]">{{ taskState(t).label }}</span>
          </span>
          <span class="truncate text-xs text-muted-foreground">{{ taskState(t).short }}</span>
        </button>
      </div>
    </div>
    <button type="button" class="self-start px-1 pt-1 text-[13px] text-muted-foreground hover:text-foreground" @click="emit('edit')">编辑里程碑</button>
  </div>
</template>
