<script setup lang="ts">
// Minimal placeholder until W1 merges its MilestoneList.vue: renders milestones and their tasks cleanly from real APIs.
import { computed } from "vue";
import { useMilestones } from "@/api/queries";
import type { ThreadView } from "@/api/views";
import { $t } from "@/i18n";

const props = defineProps<{ pid: string; threads: ThreadView[]; compact?: boolean }>();
const emit = defineEmits<{ open: [no: number]; edit: [] }>();
const milestones = useMilestones(() => props.pid);
const items = computed(() => milestones.data.value?.items ?? []);
const threadsOf = (id: string) => props.threads.filter((t) => t.milestone_id === id);
const uncategorized = computed(() => props.threads.filter((t) => !t.milestone_id));
</script>

<template>
  <section class="flex flex-col gap-3" data-milestone-list>
    <div v-if="items.length" class="flex items-center justify-between">
      <h2 class="text-[13px] font-semibold">{{ $t("里程碑") }}</h2>
      <button type="button" class="text-xs text-muted-foreground hover:text-foreground" @click="emit('edit')">{{ $t("编辑") }}</button>
    </div>
    <div v-for="m in items" :key="m.id" class="overflow-hidden rounded-xl border bg-panel">
      <div class="flex items-center justify-between gap-2 border-b px-3.5 py-2.5 text-sm font-medium">
        <span class="truncate">{{ m.title }}</span>
        <span class="shrink-0 text-xs text-muted-foreground tabular-nums">{{ m.tasks_done }}/{{ m.tasks_total }}</span>
      </div>
      <div v-if="threadsOf(m.id).length" class="flex flex-col divide-y">
        <button v-for="t in threadsOf(m.id)" :key="t.id" type="button" class="px-3.5 py-2 text-left text-sm hover:bg-raised/50" @click="emit('open', t.no)">
          #{{ t.no }} {{ t.title }}
        </button>
      </div>
    </div>
    <div v-if="uncategorized.length" class="flex flex-col divide-y overflow-hidden rounded-xl border bg-panel">
      <button v-for="t in uncategorized" :key="t.id" type="button" class="px-3.5 py-2 text-left text-sm hover:bg-raised/50" @click="emit('open', t.no)">
        #{{ t.no }} {{ t.title }}
      </button>
    </div>
  </section>
</template>
