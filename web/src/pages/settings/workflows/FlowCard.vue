<script setup lang="ts">
// A flow drawn small (the hover card in 项目设置 → 高级, the template cards): its description, the steps in columns
// (one column per depth, parallel steps stacked), and its branch and reject notes (unless notes is false).
import { $t } from "@/i18n";
import { computed } from "vue";
import type { FlowDraft } from "@/api/views";
import { cn } from "@/lib/utils";
import { flowPreview, kindLabel, roleLabel, type RoleChoice } from "./flow";

const props = withDefaults(defineProps<{ flow: Pick<FlowDraft, "name" | "description" | "steps" | "edges">; roles: RoleChoice[]; notes?: boolean }>(), { notes: true });
const view = computed(() => flowPreview(props.flow));
const TONE: Record<string, string> = {
  work: "bg-sky-500/10 text-sky-700 dark:text-sky-300",
  review: "bg-amber-500/15 text-amber-700 dark:text-amber-300",
  decision: "bg-violet-500/10 text-violet-700 dark:text-violet-300",
  approval: "bg-emerald-500/10 text-emerald-700 dark:text-emerald-300",
};
</script>

<template>
  <div class="flex flex-col gap-3 p-1">
    <div class="flex flex-col gap-0.5">
      <span class="text-sm font-semibold">{{ flow.name }}</span>
      <span v-if="flow.description" class="text-[13px] leading-5 text-muted-foreground">{{ flow.description }}</span>
    </div>
    <div v-if="view.columns.length" class="flex items-center gap-1.5 overflow-x-auto pb-1">
      <template v-for="(col, i) in view.columns" :key="i">
        <span v-if="i > 0" class="shrink-0 text-muted-foreground" aria-hidden="true">→</span>
        <div class="flex shrink-0 flex-col gap-1.5">
          <div v-for="s in col" :key="s.id" :class="cn('w-[112px] rounded-lg border border-border bg-panel px-2 py-1.5 shadow-sm', s.optional && 'border-dashed border-muted-foreground/60')">
            <div class="flex items-center justify-between gap-1">
              <span class="truncate text-xs font-semibold">{{ s.name }}</span>
              <span :class="cn('shrink-0 rounded px-1 text-[10px] leading-4', TONE[s.kind ?? 'work'])">{{ kindLabel(s.kind) }}</span>
            </div>
            <div v-if="s.optional || s.role" class="flex items-center gap-1 text-[11px] text-muted-foreground">
              <span v-if="s.optional" class="shrink-0 rounded border border-dashed px-1 text-[10px] leading-4">{{ $t("可选") }}</span>
              <span class="truncate">{{ roleLabel(s.role, roles) }}</span>
            </div>
          </div>
        </div>
      </template>
    </div>
    <span v-else class="text-[13px] text-muted-foreground">{{ $t("这个流程还没有步骤") }}</span>
    <ul v-if="notes && (view.branches.length || view.rejects.length)" class="flex flex-col gap-0.5 text-xs text-muted-foreground">
      <li v-for="(b, i) in view.branches" :key="'b' + i">{{ $t("{from} 条件“{label}” → {to}", b) }}</li>
      <li v-for="(r, i) in view.rejects" :key="'r' + i" class="text-brand">{{ $t("{from} 不通过 → 退回 {to}", r) }}</li>
    </ul>
  </div>
</template>
