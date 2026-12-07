<script setup lang="ts">
// One tool call of a run's chat, folded by default: icon, name, argument summary, ✓/✕ and the
// time it took (a spinner while it runs); unfolded: the input and its output.
import { $t } from "@/i18n";
import { FilePenLine, FileText, Search, Terminal, Wrench } from "lucide-vue-next";
import { computed, type Component } from "vue";
import FoldRow from "@/components/app/FoldRow.vue";
import Spin from "@/components/app/Spin.vue";
import { formatToolDuration, isSearchTool, toolCategory, toolName, toolSummary, type ToolCategory } from "./chatStream";
import type { AgentRunEntry } from "./agents";

const props = defineProps<{ entry: AgentRunEntry; live?: boolean }>();

const ICONS: Record<ToolCategory, Component> = { read: FileText, edit: FilePenLine, shell: Terminal, web: Search, platform: Wrench, other: Wrench };
const category = computed(() => toolCategory(props.entry));
const icon = computed(() => (isSearchTool(props.entry.tool) ? Search : ICONS[category.value] ?? Wrench));
const name = computed(() => toolName(props.entry.tool) || $t("工具"));
const summary = computed(() => toolSummary(props.entry));
const input = computed(() => {
  const text = props.entry.input || props.entry.summary || "";
  return text && category.value === "shell" ? `$ ${text}` : text;
});
const took = computed(() => formatToolDuration(props.entry.duration_ms));
const running = computed(() => props.entry.ok == null && props.live);
</script>

<template>
  <FoldRow :icon="icon" :foldable="Boolean(input || entry.output)" data-tool-row :data-tool="name">
    <span class="shrink-0 font-mono text-xs font-semibold text-foreground">{{ name }}</span>
    <span class="min-w-0 flex-1 truncate font-mono text-xs text-muted-foreground">{{ summary }}</span>
    <span class="flex shrink-0 items-center gap-1 text-xs tabular-nums" data-tool-status>
      <Spin v-if="running" color="currentColor" :size="11" :label="$t('运行中')" />
      <span v-else-if="entry.ok === true" class="text-ok">✓</span>
      <span v-else-if="entry.ok === false" class="text-destructive">✕</span>
      <span v-if="took && !running" class="text-muted-foreground/70">{{ took }}</span>
    </span>
    <template #body>
      <div class="flex min-w-0 flex-col gap-2 text-xs" data-tool-body>
        <pre v-if="input" class="scroll-thin m-0 max-h-40 overflow-auto whitespace-pre-wrap break-all rounded-lg border bg-well px-2.5 py-2 font-mono text-[11.5px] leading-relaxed text-foreground">{{ input }}</pre>
        <template v-if="entry.output">
          <div class="border-t border-dashed" />
          <pre
            :class="[
              'scroll-thin m-0 max-h-56 overflow-auto whitespace-pre-wrap break-all font-mono text-[11.5px] leading-relaxed',
              entry.ok === false ? 'text-destructive' : 'text-muted-foreground',
            ]"
            data-tool-output
          >{{ entry.output }}</pre>
        </template>
        <span v-else-if="entry.ok != null" class="text-muted-foreground">{{ entry.ok ? $t("已完成，无输出") : $t("调用失败") }}</span>
      </div>
    </template>
  </FoldRow>
</template>
