<script setup lang="ts">
// The timer pill: ⏰, how many wake-ups wait and the next one's countdown. While one is due (the
// server is firing it) it reads 到点 in an orange outline; its width stays put. `compact` (the narrow
// thread panel, whose header has little room) leaves the countdown out. Clicks fall through.
import { $t } from "@/i18n";
import { AlarmClock } from "lucide-vue-next";
import { computed, inject, ref } from "vue";
import type { ScheduleView } from "@/api/views";
import { countdown, wakeupPhase } from "@/lib/schedules";
import { cn } from "@/lib/utils";
import { WAKEUP_NOW } from "./wakeups";

const props = defineProps<{ items: ScheduleView[]; place: "header" | "composer"; compact?: boolean }>();
const now = inject(WAKEUP_NOW, ref(Date.now()));
const due = computed(() => props.items.some((s) => wakeupPhase(s, now.value) === "due"));
const next = computed(() => props.items.find((s) => wakeupPhase(s, now.value) === "pending"));
const left = computed(() => (props.compact ? "" : due.value ? $t("到点") : next.value?.next_run_at ? countdown(Date.parse(next.value.next_run_at) - now.value) : ""));
const label = computed(() => $t("定时器（{n} 个）", { n: props.items.length }));
const LOOK = {
  header: "h-8 rounded-lg px-1.5 text-[#4A4843] hover:bg-raised aria-expanded:bg-raised dark:text-foreground/80",
  composer: "h-7 rounded-full border-border bg-panel px-2.5 text-[#4A4843] dark:text-foreground/80",
};
</script>

<template>
  <button
    type="button"
    :aria-label="label"
    :title="label"
    :class="cn('flex shrink-0 items-center gap-1 border border-transparent text-xs tabular-nums transition-colors', LOOK[place], compact && 'gap-0.5 px-1', due && 'border-[#F0C9A8] bg-[#FFF9F4] text-[#B4530B] dark:border-[#F0A06B]/40 dark:bg-[#F0A06B]/10 dark:text-[#F0A06B]')"
    :data-due="due ? '' : undefined"
    data-wakeup-pill
  >
    <AlarmClock :class="place === 'header' ? 'size-[17px]' : 'size-[15px]'" :stroke-width="1.8" />
    <span>{{ items.length }}</span>
    <template v-if="left">
      <span class="opacity-50">·</span>
      <span class="min-w-[2.6em] text-left" data-wakeup-left>{{ left }}</span>
    </template>
  </button>
</template>
