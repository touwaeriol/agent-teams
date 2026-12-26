<script setup lang="ts">
// 目标里的每一项: who works on each point of the goal, the ones nobody does standing out.
import { $t } from "@/i18n";
import { AlertCircle, Check, CircleDot, CircleDashed } from "lucide-vue-next";
import type { Component } from "vue";
import { RouterLink } from "vue-router";
import type { GoalItem } from "@/api/views";
import { cn } from "@/lib/utils";
import { goalLook, isMissing } from "./observer";

defineProps<{ pid: string; items: GoalItem[]; titles: Map<number, string> }>();
const ICON: Record<GoalItem["status"], Component> = { done: Check, active: CircleDot, waiting: CircleDot, review: CircleDot, todo: CircleDashed, missing: AlertCircle };
const iconOf = (i: GoalItem) => ICON[isMissing(i) ? "missing" : i.status];
</script>

<template>
  <div class="divide-y overflow-hidden rounded-xl border bg-panel" data-goal-items>
    <div v-for="i in items" :key="i.title" :class="cn('flex items-start gap-3 px-4 py-3', isMissing(i) && 'bg-bad/5')" :data-goal-missing="isMissing(i) || undefined">
      <component :is="iconOf(i)" :class="cn('mt-0.5 size-4 shrink-0', goalLook(i).text)" :stroke-width="2" aria-hidden="true" />
      <div class="flex min-w-0 flex-1 flex-col gap-1.5">
        <span class="at-wrap text-[14px] font-medium leading-5">{{ i.title }}</span>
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
