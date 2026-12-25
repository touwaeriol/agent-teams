<script setup lang="ts">
// One box of the flow chart: step name, who does it (if named), the kind, and a dashed frame when optional.
// The fixed final「交付」step (isDelivery) shows its delivery mode directly on the node and has no outgoing handle.
import { $t } from "@/i18n";
import { Handle, Position } from "@vue-flow/core";
import { computed } from "vue";
import { cn } from "@/lib/utils";
import type { FlowDirection } from "./flow";

export interface StepNodeData {
  name: string;
  who: string;
  kind: string;
  tone: string;
  missing: boolean;
  optional: boolean;
  dir: FlowDirection;
  agent?: string;
  copies?: number;
  join?: { label: string; tip: string[] };
  cost?: string;
  isDelivery?: boolean;
  deliveryLabel?: string;
}

const props = defineProps<{ data: StepNodeData; selected?: boolean }>();
const vertical = computed(() => props.data.dir === "TB");
const stacked = computed(() => (props.data.copies ?? 1) > 1);
const frame = "rounded-xl border bg-panel";
</script>

<template>
  <div class="relative" :data-delivery-node="data.isDelivery ? '' : undefined">
    <template v-if="stacked">
      <div aria-hidden="true" :class="cn(frame, 'absolute inset-0 translate-x-2 translate-y-2 border-border')" />
      <div aria-hidden="true" :class="cn(frame, 'absolute inset-0 translate-x-1 translate-y-1 border-border')" />
    </template>
    <div
      :class="
        cn(
          frame,
          'relative min-w-[156px] max-w-[210px] px-3 py-2 text-left shadow-sm transition-colors',
          data.isDelivery && !selected && 'border-teal-500/45 bg-teal-500/[0.04]',
          selected ? 'border-brand ring-2 ring-brand/30' : !data.isDelivery && 'border-border',
          data.optional && cn('border-dashed', !selected && 'border-muted-foreground/60'),
          data.missing && 'border-destructive/60',
        )
      "
    >
      <Handle type="target" :position="vertical ? Position.Top : Position.Left" class="!size-2.5 !border-2 !border-panel !bg-muted-foreground" />
      <el-tooltip v-if="data.join" placement="top" :show-after="200">
        <template #content>
          <div class="flex max-w-[260px] flex-col gap-0.5 text-xs leading-5">
            <span v-for="(line, i) in data.join.tip" :key="i">{{ line }}</span>
          </div>
        </template>
        <span
          data-join
          :class="
            cn(
              'absolute z-10 whitespace-nowrap rounded-full border border-blue-500/40 bg-panel px-1.5 text-[10px] leading-4 text-blue-700 dark:text-blue-300',
              vertical ? 'left-1/2 top-0 -translate-x-1/2 -translate-y-[calc(100%+6px)]' : 'right-full top-0 mr-1 -translate-y-1/2',
            )
          "
        >
          {{ data.join.label }}
        </span>
      </el-tooltip>
      <div class="flex items-center justify-between gap-2">
        <span class="truncate text-[13px] font-semibold">{{ data.name }}</span>
        <span class="flex shrink-0 items-center gap-1">
          <span v-if="stacked" data-copies class="rounded bg-foreground/10 px-1 text-[11px] font-semibold leading-[18px]">×{{ data.copies }}</span>
          <span :class="cn('rounded px-1.5 text-[11px] font-medium leading-[18px]', data.tone)">{{ data.kind }}</span>
        </span>
      </div>
      <div v-if="data.isDelivery" class="mt-0.5 truncate text-xs font-medium text-teal-700 dark:text-teal-300" :title="data.deliveryLabel">
        {{ data.deliveryLabel }}
      </div>
      <div v-else-if="data.optional || data.who" class="mt-0.5 flex items-center gap-1 text-xs">
        <span v-if="data.optional" class="shrink-0 rounded border border-dashed border-muted-foreground/60 px-1 text-[11px] leading-4 text-muted-foreground">{{ $t("可选") }}</span>
        <span :class="cn('truncate', data.missing ? 'text-destructive' : 'text-muted-foreground')">{{ data.who }}</span>
      </div>
      <div v-if="data.agent && !data.isDelivery" class="mt-0.5 truncate font-mono text-[11px] text-muted-foreground" :title="data.agent">{{ data.agent }}</div>
      <Handle v-if="!data.isDelivery" type="source" :position="vertical ? Position.Bottom : Position.Right" class="!size-2.5 !border-2 !border-panel !bg-brand" />
    </div>
    <div v-if="data.cost" data-cost class="absolute left-0 top-full mt-2.5 whitespace-nowrap text-[11px] text-muted-foreground">{{ data.cost }}</div>
  </div>
</template>
