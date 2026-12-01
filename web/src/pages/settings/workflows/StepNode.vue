<script setup lang="ts">
// One box of the flow chart: step name, who does it (if named), the kind, and a dashed frame when optional. Handles on the left (in) and
// right (out), or top and bottom when the chart reads top to bottom; drag from the out dot of one step to another to connect them.
import { $t } from "@/i18n";
import { Handle, Position } from "@vue-flow/core";
import { computed } from "vue";
import { cn } from "@/lib/utils";
import type { FlowDirection } from "./flow";

const props = defineProps<{ data: { name: string; who: string; kind: string; tone: string; missing: boolean; optional: boolean; dir: FlowDirection }; selected?: boolean }>();
const vertical = computed(() => props.data.dir === "TB");
</script>

<template>
  <div
    :class="
      cn(
        'min-w-[150px] max-w-[190px] rounded-xl border bg-panel px-3 py-2 text-left shadow-sm transition-colors',
        selected ? 'border-brand ring-2 ring-brand/30' : 'border-border',
        data.optional && cn('border-dashed', !selected && 'border-muted-foreground/60'),
        data.missing && 'border-destructive/60',
      )
    "
  >
    <Handle type="target" :position="vertical ? Position.Top : Position.Left" class="!size-2.5 !border-2 !border-panel !bg-muted-foreground" />
    <div class="flex items-center justify-between gap-2">
      <span class="truncate text-[13px] font-semibold">{{ data.name }}</span>
      <span :class="cn('shrink-0 rounded px-1.5 text-[11px] leading-[18px]', data.tone)">{{ data.kind }}</span>
    </div>
    <div v-if="data.optional || data.who" class="mt-0.5 flex items-center gap-1 text-xs">
      <span v-if="data.optional" class="shrink-0 rounded border border-dashed border-muted-foreground/60 px-1 text-[11px] leading-4 text-muted-foreground">{{ $t("可选") }}</span>
      <span :class="cn('truncate', data.missing ? 'text-destructive' : 'text-muted-foreground')">{{ data.who }}</span>
    </div>
    <Handle type="source" :position="vertical ? Position.Bottom : Position.Right" class="!size-2.5 !border-2 !border-panel !bg-brand" />
  </div>
</template>
