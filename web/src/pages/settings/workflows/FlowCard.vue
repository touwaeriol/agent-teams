<script setup lang="ts">
// A flow drawn small (项目设置 → 流程和交付, the template cards): its description (unless bare), the steps in columns (one per
// depth, parallel steps stacked) ending with its delivery (if it has one), and its branch and reject notes (unless notes is false).
import { $t } from "@/i18n";
import { computed } from "vue";
import type { FlowDraft } from "@/api/views";
import { ciLabel, deliveryLabel } from "@/lib/delivery";
import { cn } from "@/lib/utils";
import { BOX_TONE, DELIVERY_BOX, flowPreview, kindLabel, roleLabel, type RoleChoice } from "./flow";

const props = withDefaults(
  defineProps<{
    flow: Pick<FlowDraft, "name" | "description" | "steps" | "edges" | "delivery" | "ci" | "no_delivery">;
    roles: RoleChoice[];
    notes?: boolean;
    bare?: boolean;
  }>(),
  { notes: true, bare: false },
);

const view = computed(() => flowPreview(props.flow));
const delivery = computed(() => deliveryLabel(props.flow.delivery));
const ci = computed(() => ciLabel(props.flow.ci));
</script>

<template>
  <div :class="cn('flex flex-col gap-2.5', !bare && 'p-1')">
    <div v-if="!bare" class="flex flex-col gap-0.5">
      <span class="text-sm font-semibold">{{ flow.name }}</span>
      <span v-if="flow.description" class="text-[13px] leading-5 text-muted-foreground">{{ flow.description }}</span>
    </div>
    <!-- One row while it fits the card; else the delivery wraps under the steps, which then scroll: it never covers them. -->
    <div class="flex flex-wrap items-center gap-1.5">
      <div v-if="view.columns.length > 0" data-flow-steps class="scroll-thin flex max-w-full items-center gap-1.5 overflow-x-auto pb-1">
        <template v-for="(col, i) in view.columns" :key="i">
          <span v-if="i > 0" class="shrink-0 text-muted-foreground" aria-hidden="true">→</span>
          <div class="flex shrink-0 flex-col gap-1.5">
            <div v-for="s in col" :key="s.id" :class="cn('w-[116px] rounded-lg border border-border bg-panel px-2 py-1.5 shadow-sm', s.optional && 'border-dashed border-muted-foreground/60')">
              <div class="flex items-center justify-between gap-1">
                <span class="truncate text-xs font-semibold">{{ s.name }}</span>
                <span :class="cn('shrink-0 rounded px-1 text-[10px] leading-4', BOX_TONE[s.kind ?? 'work'])">{{ kindLabel(s.kind) }}</span>
              </div>
              <div v-if="s.optional || s.role" class="flex items-center gap-1 text-[11px] text-muted-foreground">
                <span v-if="s.optional" class="shrink-0 rounded border border-dashed px-1 text-[10px] leading-4">{{ $t("可选") }}</span>
                <span class="truncate">{{ roleLabel(s.role, roles) }}</span>
              </div>
            </div>
          </div>
        </template>
      </div>
      <div v-if="!flow.no_delivery" class="flex max-w-full items-center gap-1.5 pb-1">
        <span v-if="view.columns.length > 0" class="shrink-0 text-muted-foreground" aria-hidden="true">→</span>
        <div data-flow-delivery class="w-max min-w-[128px] rounded-lg border border-teal-500/40 bg-teal-500/[0.05] px-2 py-1.5">
          <div class="truncate text-xs font-semibold">{{ DELIVERY_BOX }}</div>
          <div class="truncate text-[11px] font-medium text-teal-700 dark:text-teal-300" :title="delivery">{{ delivery }}</div>
          <div v-if="ci" data-flow-ci class="truncate text-[11px] text-muted-foreground" :title="ci">{{ ci }}</div>
        </div>
      </div>
    </div>
    <ul v-if="notes && (view.branches.length || view.rejects.length)" class="flex flex-col gap-0.5 text-xs text-muted-foreground">
      <li v-for="(b, i) in view.branches" :key="'b' + i">{{ $t("{from} 条件“{label}” → {to}", b) }}</li>
      <li v-for="(r, i) in view.rejects" :key="'r' + i" class="text-brand">{{ $t("{from} 不通过 → 退回 {to}", r) }}</li>
    </ul>
  </div>
</template>
