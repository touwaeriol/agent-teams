<script setup lang="ts">
// The sub-agents pill (#119), like the timer pill: 🤖 and how many runs are running (· queued),
// in the header from md up and above the message box on phones (each place renders it only at its
// own width), and not at all while no run is running or queued. A click opens the 子代理 view.
// `compact` (the narrow thread panel's header) leaves the queued count to the title.
import { $t } from "@/i18n";
import { Bot } from "lucide-vue-next";
import { computed } from "vue";
import { useAgents } from "@/api/queries";
import { useSingleColumn } from "@/components/shell/nav";
import { cn } from "@/lib/utils";
import { countsLine, runCounts } from "./agents";

const props = defineProps<{ tid: string; place: "header" | "composer"; compact?: boolean }>();
const emit = defineEmits<{ open: [] }>();
const phone = useSingleColumn();
const here = computed(() => (props.place === "composer") === phone.value);
const agents = useAgents(() => (here.value ? props.tid : undefined));
const counts = computed(() => runCounts(agents.data.value?.items ?? []));
const label = computed(() => $t("子代理：{line}", { line: countsLine(counts.value) }));
const LOOK = {
  header: "h-8 rounded-lg px-1.5 hover:bg-raised",
  composer: "h-7 rounded-full border-border bg-panel px-2.5",
};
</script>

<template>
  <button
    v-if="here && counts.running + counts.queued > 0"
    type="button"
    :aria-label="label"
    :title="label"
    :class="cn('flex shrink-0 items-center gap-1 border border-transparent text-xs tabular-nums text-[#4A4843] transition-colors dark:text-foreground/80', LOOK[place])"
    data-agents-pill
    @click="emit('open')"
  >
    <Bot :class="place === 'header' ? 'size-[17px]' : 'size-[15px]'" :stroke-width="1.8" />
    <span>{{ counts.running }}</span>
    <template v-if="counts.queued && !compact">
      <span class="opacity-50">·</span>
      <span class="text-muted-foreground">{{ $t("排队 {n}", { n: counts.queued }) }}</span>
    </template>
  </button>
</template>
