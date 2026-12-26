<script setup lang="ts">
// 观察员 (/projects/:pid/observer): its latest check of the project against the goal, what it noticed (and what became
// of it), and the project's part of the daily digests. It only looks and tells; the coordinator arranges.
import { $t } from "@/i18n";
import { ArrowLeft } from "lucide-vue-next";
import { computed } from "vue";
import { RouterLink, useRoute } from "vue-router";
import { projects as projectActions } from "@/api/actions";
import { errorText, useAction } from "@/api/mutations";
import { keys, useObserver, useProject, useThreads } from "@/api/queries";
import type { Finding } from "@/api/views";
import BackLink from "@/components/common/BackLink.vue";
import Callout from "@/components/common/Callout.vue";
import EmptyState from "@/components/common/EmptyState.vue";
import Loading from "@/components/common/Loading.vue";
import Spinner from "@/components/common/Spinner.vue";
import ScrollPage from "@/components/shell/ScrollPage.vue";
import { useNow } from "@/lib/useNow";
import { shortDate } from "@/lib/utils";
import FindingList from "./overview/FindingList.vue";
import GoalItems from "./overview/GoalItems.vue";
import { checkLine, isMissing, retryLine } from "./overview/observer";
import SeriousTag from "./overview/SeriousTag.vue";
import SideBox from "./overview/SideBox.vue";
import { markdownText } from "@/lib/markdown";
import { plainTitleOf } from "@/lib/words";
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

/** The latest check when it failed and is to be made again (switched off, nothing comes after it). */
const failed = computed(() => (o.value?.enabled && !o.value.running && o.value.latest?.status === "failed" ? o.value.latest : null));
const now = useNow(() => Boolean(failed.value));
const retry = computed(() => retryLine(failed.value?.next_try_at, now.value));

const enable = useAction((id: string) => projectActions.update(id, { observer: true }), {
  invalidate: () => [keys.observer(pid.value), keys.project(pid.value), keys.projects],
  success: $t("已开启，每天早上 8 点和里程碑完成时检查"),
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
            <p class="text-[13px] text-muted-foreground" data-observer-state><Spinner v-if="o.running" decorative class="mr-1.5 size-3 align-[-1px] text-info" />{{ checkLine(o) }} · {{ $t("独立对照项目目标检查，只提醒、不派活") }}</p>
          </div>
        </header>

        <Callout v-if="!o.enabled" data-observer-off>
          <p>{{ $t("观察员关着，不会对照目标检查。开启后每天早上 8 点和里程碑完成时检查一次，会用你的模型额度；没有变化就跳过。") }}</p>
          <p>{{ $t("没推进、CI 失败、节点离线这类问题仍会提示，它们不用模型。") }}</p>
          <el-button type="primary" size="small" class="mt-2" :loading="enable.isPending.value" data-observer-enable @click="enable.mutate(pid)">{{ $t("开启观察员") }}</el-button>
        </Callout>

        <Callout v-if="failed" tone="warn" data-observer-failed>
          <p class="at-wrap">{{ $t("最近一次检查没跑成：{error}", { error: failed.error || $t("没有给出原因") }) }}</p>
          <p v-if="retry" data-observer-retry>{{ retry }}</p>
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
          <p v-if="o.check?.summary" class="at-wrap text-[13px] leading-5 text-muted-foreground">{{ markdownText(o.check.summary) }}</p>
        </section>

        <SideBox :title="$t('值得关注')" :count="open.length"><FindingList :pid="pid" :findings="open" /></SideBox>

        <section v-if="handled.length" class="flex flex-col gap-2.5" data-findings-handled>
          <h2 class="text-[14px] font-semibold">{{ $t("处理过的") }}</h2>
          <div class="divide-y rounded-xl border bg-panel">
            <div v-for="f in handled" :key="f.id" class="flex items-center gap-3 px-4 py-2.5 text-[13px]">
              <span class="at-wrap min-w-0 flex-1 text-muted-foreground"><SeriousTag v-if="f.severity === 'serious'" class="mr-1.5" />{{ plainTitleOf(f) }}</span>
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
              <p class="at-wrap min-w-0 flex-1 text-[13.5px] leading-5">{{ markdownText(d.text) }}</p>
            </div>
          </div>
        </section>
      </div>
    </main>
  </ScrollPage>
</template>
