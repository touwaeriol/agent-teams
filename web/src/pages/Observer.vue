<script setup lang="ts">
// 观察员 (/projects/:pid/observer): its latest check of the project against the goal, what it noticed (and what became
// of it), and the project's part of the daily digests. It only looks and tells; the coordinator arranges.
import { $t } from "@/i18n";
import { ArrowLeft } from "lucide-vue-next";
import { computed } from "vue";
import { RouterLink, useRoute } from "vue-router";
import { errorText } from "@/api/mutations";
import { useObserver, useProject, useThreads } from "@/api/queries";
import type { Finding } from "@/api/views";
import BackLink from "@/components/common/BackLink.vue";
import Callout from "@/components/common/Callout.vue";
import EmptyState from "@/components/common/EmptyState.vue";
import Loading from "@/components/common/Loading.vue";
import ScrollPage from "@/components/shell/ScrollPage.vue";
import { shortDate, timeAgo } from "@/lib/utils";
import FindingList from "./overview/FindingList.vue";
import GoalItems from "./overview/GoalItems.vue";
import { isMissing } from "./overview/observer";
import SideBox from "./overview/SideBox.vue";
import { useMoveFinding } from "./overview/useMoveFinding";

const route = useRoute();
const pid = computed(() => String(route.params.pid ?? ""));
const homePath = computed(() => `/projects/${pid.value}/overview`);
const project = useProject(pid);
const query = useObserver(pid);
const o = computed(() => query.data.value);
const threads = useThreads(pid);
const titles = computed(() => new Map(threads.data.value?.map((t) => [t.no, t.title])));

const items = computed(() => o.value?.check?.items ?? []);
const missing = computed(() => items.value.filter(isMissing).length);
const open = computed(() => o.value?.findings.filter((f) => f.status === "open") ?? []);
const handled = computed(() => o.value?.findings.filter((f) => f.status !== "open") ?? []);
const move = useMoveFinding();
const restore = (f: Finding) => move.mutate({ pid: pid.value, fid: f.id, status: "open" });

const state = computed(() => {
  if (o.value?.running) return $t("正在检查");
  const at = o.value?.check?.finished_at;
  return at ? $t("上次检查：{at}", { at: timeAgo(at) }) : $t("还没有检查过");
});
const NOTE = "rounded-xl border border-dashed bg-panel p-6 text-center text-[13px] text-muted-foreground";
</script>

<template>
  <ScrollPage :title="$t('观察员')">
    <EmptyState v-if="!o && query.error.value" class="m-4" :title="$t('打不开观察员')" :description="errorText(query.error.value)">
      <template #action><el-button size="small" @click="query.refetch()">{{ $t("重试") }}</el-button></template>
    </EmptyState>
    <Loading v-else-if="!o" class="flex-1" />
    <main v-else class="px-4 pb-12 pt-4 page-sm:px-8 page-sm:pt-7" data-observer-page>
      <div class="mx-auto flex w-full max-w-[820px] flex-col gap-5">
        <header class="flex items-start gap-2">
          <BackLink :fallback="homePath" :aria-label="$t('返回')" class="flex size-9 shrink-0 items-center justify-center rounded-lg text-muted-foreground hover:bg-raised hover:text-foreground single:hidden">
            <ArrowLeft class="size-[18px]" :stroke-width="1.8" />
          </BackLink>
          <div class="flex min-w-0 flex-1 flex-col gap-1">
            <RouterLink :to="homePath" class="self-start text-xs text-muted-foreground hover:text-foreground hover:underline">{{ project.data.value?.name ?? $t("项目") }}</RouterLink>
            <h1 class="text-xl font-semibold tracking-tight page-sm:text-[22px]">{{ $t("对照目标检查") }}</h1>
            <p class="text-[13px] text-muted-foreground">{{ state }} · {{ $t("独立对照项目目标检查，只提醒、不派活") }}</p>
          </div>
        </header>

        <Callout v-if="!o.enabled" data-observer-off>
          {{ $t("这个项目没有打开每天的对照检查，卡住的任务仍然会提醒。") }}
          <RouterLink :to="`/projects/${pid}/settings`">{{ $t("去项目设置打开") }}</RouterLink>
        </Callout>

        <section v-if="project.data.value?.goal" class="flex flex-col gap-1 rounded-xl border bg-raised/45 px-4 py-3">
          <h2 class="text-xs font-medium text-muted-foreground">{{ $t("项目目标") }}</h2>
          <p class="at-wrap text-[13.5px] leading-5">{{ project.data.value.goal }}</p>
        </section>

        <section class="flex flex-col gap-2.5">
          <div class="flex items-center justify-between gap-2">
            <h2 class="text-[14px] font-semibold">{{ $t("目标里的每一项") }}</h2>
            <span v-if="items.length" class="text-xs text-muted-foreground">{{ $t("共 {n} 项", { n: items.length }) }}<span v-if="missing" class="font-medium text-bad"> · {{ $t("{n} 项没有任务负责", { n: missing }) }}</span></span>
          </div>
          <GoalItems v-if="items.length" :pid="pid" :items="items" :titles="titles" />
          <p v-else :class="NOTE">{{ $t("还没有对照结果。项目有了目标，观察员打开后每天会逐项核对。") }}</p>
          <p v-if="o.check?.summary" class="at-wrap text-[13px] leading-5 text-muted-foreground">{{ o.check.summary }}</p>
        </section>

        <SideBox :title="$t('值得关注')" :count="open.length"><FindingList :pid="pid" :findings="open" /></SideBox>

        <section v-if="handled.length" class="flex flex-col gap-2.5" data-findings-handled>
          <h2 class="text-[14px] font-semibold">{{ $t("处理过的") }}</h2>
          <div class="divide-y rounded-xl border bg-panel">
            <div v-for="f in handled" :key="f.id" class="flex items-center gap-3 px-4 py-2.5 text-[13px]">
              <span class="at-wrap min-w-0 flex-1 text-muted-foreground">{{ f.title }}</span>
              <span class="shrink-0 text-xs text-muted-foreground">{{ f.status === "handed" ? $t("已交给统筹") : $t("已忽略") }}</span>
              <el-button v-if="f.status === 'ignored'" size="small" text :disabled="move.isPending.value" @click="restore(f)">{{ $t("恢复提醒") }}</el-button>
            </div>
          </div>
        </section>

        <section class="flex flex-col gap-2.5" data-observer-digests>
          <h2 class="text-[14px] font-semibold">{{ $t("每日摘要") }}</h2>
          <p v-if="!o.digests.length" :class="NOTE">{{ $t("还没有每日摘要。有进展或要你处理的事时，每天汇总一条。") }}</p>
          <div v-else class="divide-y rounded-xl border bg-panel">
            <div v-for="d in o.digests" :key="d.at" class="flex flex-col gap-1 px-4 py-3 page-sm:flex-row page-sm:items-baseline page-sm:gap-4">
              <span class="w-24 shrink-0 text-xs font-medium text-muted-foreground">{{ shortDate(d.at) }}</span>
              <p class="at-wrap min-w-0 flex-1 text-[13.5px] leading-5">{{ d.text }}</p>
            </div>
          </div>
        </section>
      </div>
    </main>
  </ScrollPage>
</template>
