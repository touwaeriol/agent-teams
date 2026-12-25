<script setup lang="ts">
// The compact 等你处理 strip above the office (only when something waits): one chip per open
// question / approval, thread to accept, timeout warning, resuming or queued run; a click opens it
// in the session pane.
import { $t } from "@/i18n";
import { computed } from "vue";
import type { ThreadView } from "@/api/views";
import { cn } from "@/lib/utils";
import { attentionTarget, type OfficeSelection } from "./floor";
import type { AttentionItem } from "./logic";

const props = defineProps<{ items: AttentionItem[]; threads: ThreadView[] }>();
const emit = defineEmits<{ select: [sel: OfficeSelection] }>();

/** Only what the user can answer counts (the number every other page shows); warnings and queued runs are just listed. */
const waiting = computed(() => props.items.filter((i) => i.kind === "question" || i.kind === "review").length);

function label(item: AttentionItem): { tag: string; who: string; text: string; urgent: boolean } {
  switch (item.kind) {
    case "question": {
      const q = item.question;
      const who = `${q.thread_no ? `#${q.thread_no} ` : ""}${item.run?.handle ?? q.asker}`;
      return { tag: q.kind === "approval" ? $t("等你审批") : $t("等你回复"), who, text: q.text, urgent: true };
    }
    case "review":
      return { tag: $t("待验收"), who: `#${item.thread.no}`, text: item.thread.title, urgent: true };
    case "timeout_warn":
      return { tag: $t("超时预警"), who: `#${item.run.thread_no} ${item.run.handle}`, text: item.graceText, urgent: true };
    case "interrupted":
      return { tag: $t("恢复中"), who: `#${item.run.thread_no} ${item.run.handle}`, text: item.run.title, urgent: false };
    case "queued":
      return { tag: $t("排队"), who: `#${item.run.thread_no} ${item.run.handle}`, text: item.run.queue_reason || item.run.title, urgent: false };
  }
}
</script>

<template>
  <section class="flex items-center gap-2 rounded-xl border border-[hsl(var(--warn)/0.45)] bg-panel px-3 py-2" :aria-label="$t('等你处理')" data-attention-strip>
    <span class="shrink-0 text-xs font-semibold text-[hsl(var(--warn))]">{{ waiting ? `${$t("等你处理")} ${waiting}` : $t("需关注") }}</span>
    <div class="flex min-w-0 flex-1 gap-1.5 overflow-x-auto pb-0.5">
      <button
        v-for="item in items"
        :key="item.key"
        type="button"
        :class="
          cn(
            'inline-flex h-7 max-w-[320px] shrink-0 items-center gap-1.5 rounded-full border px-2.5 text-xs transition-colors hover:bg-raised',
            label(item).urgent ? 'border-[hsl(var(--warn)/0.6)] bg-[hsl(var(--warn)/0.08)]' : 'bg-panel',
          )
        "
        :data-attention-item="item.key"
        @click="emit('select', attentionTarget(item, threads))"
      >
        <span :class="cn('shrink-0 whitespace-nowrap font-medium', label(item).urgent ? 'text-[hsl(var(--warn))]' : 'text-muted-foreground')">{{ label(item).tag }}</span>
        <span class="shrink-0 whitespace-nowrap font-mono font-semibold">{{ label(item).who }}</span>
        <span class="truncate text-muted-foreground">{{ label(item).text }}</span>
      </button>
    </div>
  </section>
</template>
