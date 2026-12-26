<script setup lang="ts">
// 目标里的每一项: who works on each point of the goal, the ones nobody does standing out.
import { $t } from "@/i18n";
import { AlertCircle, CircleDashed } from "lucide-vue-next";
import { RouterLink } from "vue-router";
import type { GoalItem } from "@/api/views";
import MilestoneMark from "@/components/app/milestones/MilestoneMark.vue";
import Spinner from "@/components/common/Spinner.vue";
import { markdownText } from "@/lib/markdown";
import { cn } from "@/lib/utils";
import { goalLook, isMissing } from "./observer";

defineProps<{ pid: string; items: GoalItem[]; titles: Map<number, string> }>();
const statusOf = (i: GoalItem) => (isMissing(i) ? "missing" : i.status);
</script>

<template>
  <div class="divide-y overflow-hidden rounded-xl border bg-panel" data-goal-items>
    <div v-for="i in items" :key="i.title" :class="cn('flex items-start gap-3 px-4 py-3', isMissing(i) && 'bg-bad/5')" :data-goal-missing="isMissing(i) || undefined">
      <span :class="cn('mt-0.5 flex size-4 shrink-0 items-center justify-center', goalLook(i).text)" aria-hidden="true">
        <MilestoneMark v-if="statusOf(i) === 'done'" status="done" />
        <Spinner v-else-if="statusOf(i) === 'active'" decorative class="size-3.5" />
        <AlertCircle v-else-if="statusOf(i) === 'missing'" class="size-4" :stroke-width="2" />
        <CircleDashed v-else-if="statusOf(i) === 'todo'" class="size-4" :stroke-width="1.8" />
        <span v-else class="size-2 rounded-full bg-current" />
      </span>
      <div class="flex min-w-0 flex-1 flex-col gap-1.5">
        <span class="at-wrap text-[14px] font-medium leading-5">{{ markdownText(i.title) }}</span>
        <div class="flex flex-wrap items-center gap-1.5">
          <span v-if="isMissing(i)" class="rounded-md bg-bad/10 px-2 py-0.5 text-xs font-medium text-bad">{{ $t("没有任务负责") }}</span>
          <RouterLink v-for="no in i.threads" :key="no" :to="`/projects/${pid}/threads/${no}`" class="tap-area inline-flex max-w-full items-center gap-1 rounded-md border bg-raised/60 px-2 py-0.5 text-xs text-muted-foreground transition-colors hover:border-input hover:text-foreground">
            <span class="shrink-0 font-mono">#{{ no }}</span><span v-if="titles.get(no)" class="truncate">{{ titles.get(no) }}</span>
          </RouterLink>
        </div>
      </div>
      <span :class="cn('mt-0.5 shrink-0 text-xs font-medium', goalLook(i).text)">{{ goalLook(i).label }}</span>
    </div>
  </div>
</template>
