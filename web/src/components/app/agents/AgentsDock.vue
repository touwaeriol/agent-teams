<script setup lang="ts">
// The sub-agents' one line above the message box (where the plan card folds, #116), only while
// some run is running or queued: 子代理 · 运行中 2 · 排队 1; a click opens the 子代理 view.
import { $t } from "@/i18n";
import { Bot, ChevronRight } from "lucide-vue-next";
import { computed } from "vue";
import { useAgents } from "@/api/queries";
import { countsLine, runCounts } from "./agents";

const props = defineProps<{ tid: string }>();
const emit = defineEmits<{ open: [] }>();
const agents = useAgents(() => props.tid);
const counts = computed(() => runCounts(agents.data.value?.items ?? []));
const line = computed(() => countsLine(counts.value));
</script>

<template>
  <button
    v-if="counts.running + counts.queued > 0"
    type="button"
    class="flex h-8 w-full items-center gap-2 rounded-lg border bg-panel px-3 text-left text-xs text-muted-foreground hover:text-foreground"
    data-agents-dock
    @click="emit('open')"
  >
    <Bot class="size-3.5 shrink-0" />
    <span class="font-medium text-foreground">{{ $t("子代理") }}</span>
    <span class="min-w-0 flex-1 truncate">{{ line }}</span>
    <ChevronRight class="size-3.5 shrink-0" />
  </button>
</template>
