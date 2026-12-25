<script setup lang="ts">
// ObserverPage.vue (/projects/:pid/observer): the independent project observer's goal alignment check,
// listing every goal item with its responsible tasks & status (flagging any item without a task),
// followed by 值得关注 and 每日摘要 inside the standard ScrollPage shell.
import { AlertCircle, ArrowLeft, Check } from "lucide-vue-next";
import { computed } from "vue";
import { RouterLink, useRoute } from "vue-router";
import { useOverview, useProject, useThreads } from "@/api/queries";
import type { ThreadView } from "@/api/views";
import Spin from "@/components/app/Spin.vue";
import BackLink from "@/components/common/BackLink.vue";
import NavButton from "@/components/shell/NavButton.vue";
import ScrollPage from "@/components/shell/ScrollPage.vue";
import type { GoalItem } from "@/design/plan";
import { INK } from "@/lib/present";
import { cn } from "@/lib/utils";
import AttentionBox from "./AttentionBox.vue";
import { getProjectPlan, GOAL_STATUS_META } from "./state";

const route = useRoute();
const pid = computed(() => String(route.params.pid ?? ""));
const project = useProject(pid);
const overview = useOverview(pid);
const threadsQuery = useThreads(pid);

const plan = computed(() => getProjectPlan(pid.value));
const projectName = computed(() => project.data.value?.name ?? overview.data.value?.project.name ?? "项目");
const goalText = computed(() => plan.value.goal || project.data.value?.description || overview.data.value?.project.description || "");

const threadMap = computed(() => {
  const list = threadsQuery.data.value ?? overview.data.value?.threads ?? [];
  return new Map<number, ThreadView>(list.map((t) => [t.no, t]));
});

function isMissing(item: GoalItem): boolean {
  return item.status === "missing" || item.threads.length === 0;
}

function statusMeta(item: GoalItem) {
  return isMissing(item) ? GOAL_STATUS_META.missing : GOAL_STATUS_META[item.status];
}
</script>

<template>
  <ScrollPage title="观察员">
    <main class="flex flex-1 flex-col px-4 pb-12 pt-4 sm:px-8 sm:pt-7" data-observer-page>
      <div class="mx-auto flex w-full max-w-[820px] flex-col gap-5">
        <!-- Header -->
        <div class="flex items-start gap-2">
          <NavButton class="shrink-0 single:hidden" />
          <BackLink
            :fallback="`/projects/${pid}/overview`"
            aria-label="返回项目首页"
            class="mt-0.5 flex size-9 shrink-0 items-center justify-center rounded-lg text-muted-foreground hover:bg-raised hover:text-foreground single:hidden md:-ml-1.5"
          >
            <ArrowLeft class="size-[18px]" :stroke-width="1.8" />
          </BackLink>
          <div class="flex min-w-0 flex-1 flex-col gap-1">
            <RouterLink :to="`/projects/${pid}/overview`" class="self-start truncate text-xs text-muted-foreground hover:text-foreground hover:underline">
              {{ projectName }}
            </RouterLink>
            <h1 class="text-xl font-semibold tracking-tight sm:text-[22px]">对照目标检查</h1>
            <p class="text-[13px] text-muted-foreground">
              观察员 · 今天 {{ plan.checked_at || "08:00" }} · 独立对照项目目标检查，只提醒、不派活
            </p>
          </div>
        </div>

        <!-- Project Goal reference -->
        <section v-if="goalText" class="flex flex-col gap-1 rounded-xl border bg-raised/45 px-4 py-3">
          <span class="text-xs font-medium text-muted-foreground">项目目标</span>
          <p class="at-wrap text-[13.5px] leading-5 text-foreground">{{ goalText }}</p>
        </section>

        <!-- 1. Goal-by-goal check -->
        <section class="flex flex-col gap-2.5" data-observer-goals>
          <div class="flex items-center justify-between gap-2">
            <h2 class="text-[14px] font-semibold">目标里的每一项</h2>
            <span v-if="plan.goal_items.length > 0" class="text-xs text-muted-foreground">
              共 {{ plan.goal_items.length }} 项
              <template v-if="plan.goal_items.some(isMissing)">
                · <span class="font-medium text-destructive">{{ plan.goal_items.filter(isMissing).length }} 项没有任务负责</span>
              </template>
            </span>
          </div>

          <p v-if="plan.goal_items.length === 0" class="rounded-xl border border-dashed bg-panel p-6 text-center text-[13px] text-muted-foreground">
            还没有生成目标核对结果。在项目设置里填写项目目标后，观察员每天会逐项核对。
          </p>
          <div v-else class="divide-y overflow-hidden rounded-xl border bg-panel">
            <div
              v-for="(item, idx) in plan.goal_items"
              :key="`${item.title}-${idx}`"
              :class="cn('flex items-start gap-3 px-4 py-3', isMissing(item) && 'bg-destructive/[0.04] dark:bg-destructive/10')"
              :data-goal-missing="isMissing(item) ? '' : undefined"
            >
              <!-- Status mark -->
              <span class="mt-0.5 flex size-4 shrink-0 items-center justify-center" aria-hidden="true">
                <AlertCircle v-if="isMissing(item)" class="size-4 text-destructive" :stroke-width="2" />
                <span v-else-if="item.status === 'done'" class="flex size-4 items-center justify-center rounded-full bg-[#2E7D4F] text-white">
                  <Check class="size-2.5" :stroke-width="3.2" />
                </span>
                <Spin v-else-if="item.status === 'active'" :color="INK.doing" :size="14" />
                <span v-else-if="item.status === 'waiting'" class="size-2.5 rounded-full bg-[#C2570C]" />
                <span v-else-if="item.status === 'review'" class="size-2.5 rounded-full bg-[#7A4FD1]" />
                <span v-else class="size-3.5 rounded-full border-[1.5px] border-input" />
              </span>

              <!-- Goal title & responsible tasks -->
              <div class="flex min-w-0 flex-1 flex-col gap-1.5">
                <span class="at-wrap text-[14px] font-medium leading-5 text-foreground">{{ item.title }}</span>
                <div class="flex flex-wrap items-center gap-1.5">
                  <span
                    v-if="isMissing(item)"
                    class="inline-flex items-center rounded-md bg-destructive/10 px-2 py-0.5 text-xs font-medium text-destructive"
                  >
                    没有任务负责
                  </span>
                  <RouterLink
                    v-for="no in item.threads"
                    :key="no"
                    :to="`/projects/${pid}/threads/${no}`"
                    class="inline-flex max-w-full items-center gap-1 rounded-md border border-border bg-raised/60 px-2 py-0.5 text-xs text-muted-foreground transition-colors hover:border-input hover:text-foreground"
                  >
                    <span class="shrink-0 font-mono">#{{ no }}</span>
                    <span v-if="threadMap.get(no)" class="truncate">{{ threadMap.get(no)?.title }}</span>
                  </RouterLink>
                </div>
              </div>

              <!-- Status label -->
              <span
                :class="cn('mt-0.5 shrink-0 text-xs font-medium', isMissing(item) && 'font-semibold text-destructive')"
                :style="!isMissing(item) ? { color: statusMeta(item).tone } : undefined"
              >
                {{ statusMeta(item).label }}
              </span>
            </div>
          </div>
        </section>

        <!-- 2. Worth your attention -->
        <AttentionBox :pid="pid" in-observer-page />

        <!-- 3. Daily digests -->
        <section class="flex flex-col gap-2.5" data-observer-digests>
          <h2 class="text-[14px] font-semibold">每日摘要</h2>
          <p v-if="plan.digests.length === 0" class="rounded-xl border bg-panel p-4 text-[13px] text-muted-foreground">
            还没有每日摘要。有进展或待办变化时，每天早上汇总一条。
          </p>
          <div v-else class="divide-y rounded-xl border bg-panel">
            <div v-for="d in plan.digests" :key="d.date" class="flex flex-col gap-1 px-4 py-3 sm:flex-row sm:items-baseline sm:gap-4">
              <span class="w-24 shrink-0 text-xs font-medium text-muted-foreground">{{ d.date }}</span>
              <p class="at-wrap min-w-0 flex-1 text-[13.5px] leading-5 text-foreground">{{ d.text }}</p>
            </div>
          </div>
        </section>
      </div>
    </main>
  </ScrollPage>
</template>
