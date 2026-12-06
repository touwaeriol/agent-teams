<script setup lang="ts">
// Zero-migration stitched session transcript modal for a sub-agent run:
// instruction + mid-run messages + timeline milestones + live output stream/latest reply + delivery summary.
import { $t } from "@/i18n";
import { computed } from "vue";
import type { ActivityView } from "@/api/views";
import AdaptiveSheet from "@/components/common/AdaptiveSheet.vue";
import { cn } from "@/lib/utils";
import { buildRunTranscript, defLine, type AgentRunDetail } from "./agents";

const props = defineProps<{
  run: AgentRunDetail | null;
  threadNo?: number | null;
  liveTail?: string;
  activities?: ActivityView[];
}>();
const open = defineModel<boolean>("open", { required: true });

const blocks = computed(() => (props.run ? buildRunTranscript(props.run, props.liveTail ?? "", props.activities ?? []) : []));
const heading = computed(() => {
  if (!props.run) return $t("会话全文");
  const prefix = props.threadNo || props.run.thread_no ? `#${props.threadNo ?? props.run.thread_no} / ${props.run.handle}` : props.run.handle;
  return $t("{name} · 会话全文", { name: prefix });
});
const sub = computed(() => (props.run ? [props.run.title, defLine(props.run)].filter(Boolean).join(" · ") : ""));
</script>

<template>
  <AdaptiveSheet v-model:open="open" :title="heading" :description="sub" width="min(720px, calc(100vw - 32px))" detent="large">
    <div class="flex flex-col gap-3 py-1" data-agent-transcript>
      <p v-if="blocks.length === 0" class="py-6 text-center text-[13px] text-muted-foreground">{{ $t("暂无会话记录") }}</p>
      <section
        v-for="b in blocks"
        :key="b.key"
        :class="
          cn(
            'flex flex-col gap-1.5 rounded-xl border p-3.5 text-[13px]',
            b.kind === 'instruction' || b.kind === 'message' ? 'bg-raised/60' : b.kind === 'summary' ? 'border-[#2E7D4F]/30 bg-[#2E7D4F]/8' : 'bg-panel',
          )
        "
      >
        <div class="flex flex-wrap items-center justify-between gap-2 text-xs text-muted-foreground">
          <strong class="font-semibold text-foreground">{{ b.author }}</strong>
          <span v-if="b.time" class="font-mono">{{ b.time }}</span>
        </div>
        <pre
          v-if="b.kind === 'output'"
          class="scroll-thin m-0 max-h-[340px] overflow-auto whitespace-pre-wrap rounded-lg bg-[#171922] p-3 font-mono text-xs leading-relaxed text-[#E5E2DA]"
        >{{ b.text }}</pre>
        <div v-else class="at-wrap whitespace-pre-wrap leading-relaxed">{{ b.text }}</div>
        <ul v-if="b.checks?.length" class="mt-1 flex flex-col gap-1 text-xs">
          <li v-for="c in b.checks" :key="c.command" :class="c.ok ? 'text-[#2E7D4F] dark:text-[#5FD08A]' : 'text-destructive'">
            {{ c.ok ? "✓" : "✗" }} <code class="font-mono">{{ c.command }}</code>
          </li>
        </ul>
      </section>
    </div>
  </AdaptiveSheet>
</template>
