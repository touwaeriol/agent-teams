<script setup lang="ts">
// Top "等你处理" queue on the Office live tab:
// Aggregates open questions/permission approvals, review threads, timeout warnings, interrupted & queued runs.
// Collapses into a single compact green status line when 0 items need attention.
import { $t } from "@/i18n";
import { ArrowUpRight } from "lucide-vue-next";
import { RouterLink } from "vue-router";
import type { AgentRunView } from "@/api/views";
import WaitingCard from "@/components/app/cards/WaitingCard.vue";
import { runTimeLabel } from "@/components/app/agents/agents";
import Panel from "@/components/common/Panel.vue";
import { timeAgo } from "@/lib/utils";
import type { AttentionItem } from "./logic";

defineProps<{
  pid: string;
  items: AttentionItem[];
  now: number;
}>();

const emit = defineEmits<{
  openRun: [run: AgentRunView, message?: boolean];
  cancelRun: [run: AgentRunView];
}>();
</script>

<template>
  <!-- 0 items -> single-line green status bar -->
  <div
    v-if="items.length === 0"
    class="flex flex-wrap items-center justify-between gap-2 rounded-xl border bg-panel px-4 py-2.5 text-xs"
    data-attention-empty
  >
    <span class="flex items-center gap-2 font-medium text-[#2E7D4F] dark:text-[#5FD08A]">
      <span class="size-2 rounded-full bg-current" />
      {{ $t("当前没有等待你处理的审批、提问或超时预警") }}
    </span>
    <span class="text-muted-foreground">{{ $t("所有活跃会话正在正常推进") }}</span>
  </div>

  <!-- >0 items -> actionable attention cards -->
  <Panel v-else padding="sm" class="border-[hsl(var(--warn)/0.45)]" :label="$t('等你处理')" data-attention-panel>
    <template #title>
      <span>{{ $t("等你处理") }}</span>
      <span class="rounded-full bg-[hsl(var(--warn)/0.15)] px-2 py-0.5 text-xs font-semibold text-[hsl(var(--warn))]">
        {{ $t("{n} 项", { n: items.length }) }}
      </span>
    </template>
    <template #description>{{ $t("聚合提问卡、命令权限请求、待验收讨论串、超时预警、中断恢复与排队原因") }}</template>

    <div class="grid grid-cols-[repeat(auto-fit,minmax(min(290px,100%),1fr))] gap-2.5">
      <template v-for="item in items" :key="item.key">
        <!-- Question or Permission Request -->
        <div
          v-if="item.kind === 'question'"
          class="flex flex-col gap-2 rounded-xl border border-l-[3px] border-l-[hsl(var(--warn))] bg-background p-3"
        >
          <div class="flex items-center justify-between gap-2 text-xs">
            <span class="flex items-center gap-1.5">
              <span class="rounded-full bg-[hsl(var(--warn)/0.14)] px-2 py-0.5 text-[11px] font-medium text-[hsl(var(--warn))]">
                {{ item.question.kind === "approval" ? $t("权限请求") : $t("提问卡") }}
              </span>
              <span class="font-mono font-semibold">
                <template v-if="item.question.thread_no">#{{ item.question.thread_no }} / </template>{{ item.question.asker || $t("组长") }}
              </span>
            </span>
            <span class="text-[11px] text-muted-foreground">{{ timeAgo(item.question.created_at) }}</span>
          </div>
          <WaitingCard :cid="item.question.conversation_id" :pid="pid" :question="item.question" />
          <div class="flex flex-wrap items-center justify-between gap-2 pt-0.5">
            <RouterLink
              :to="item.question.thread_no ? `/projects/${pid}/threads/${item.question.thread_no}` : `/projects/${pid}`"
              class="inline-flex items-center gap-0.5 text-xs text-muted-foreground hover:text-foreground"
            >
              {{ $t("去对话查看") }} <ArrowUpRight class="size-3.5" />
            </RouterLink>
            <button
              v-if="item.run"
              type="button"
              class="h-6 rounded-md border bg-panel px-2 text-xs hover:bg-raised"
              @click="emit('openRun', item.run)"
            >
              {{ $t("查看 {name} 详情 →", { name: item.run.handle }) }}
            </button>
          </div>
        </div>

        <!-- Thread waiting for review/acceptance -->
        <div
          v-else-if="item.kind === 'review'"
          class="flex flex-col justify-between gap-2 rounded-xl border border-l-[3px] border-l-[#6E56CF] bg-background p-3"
        >
          <div class="flex flex-col gap-1.5">
            <div class="flex items-center justify-between gap-2 text-xs">
              <span class="flex items-center gap-1.5">
                <span class="rounded-full bg-[#6E56CF]/14 px-2 py-0.5 text-[11px] font-medium text-[#6E56CF] dark:text-[#B49CF2]">{{ $t("待验收") }}</span>
                <strong class="font-mono">#{{ item.thread.no }}</strong>
              </span>
              <span v-if="item.thread.pr_number" class="font-mono text-[11px] text-[#2E7D4F] dark:text-[#5FD08A]">PR #{{ item.thread.pr_number }}</span>
            </div>
            <p class="at-wrap m-0 text-[13px] font-medium">{{ item.thread.title }}</p>
          </div>
          <div class="flex items-center pt-1">
            <RouterLink
              :to="`/projects/${pid}/threads/${item.thread.no}`"
              class="inline-flex h-7 items-center gap-1 rounded-md bg-primary px-2.5 text-xs font-medium text-primary-foreground hover:opacity-90"
            >
              {{ $t("去讨论串验收 →") }}
            </RouterLink>
          </div>
        </div>

        <!-- Timeout warning run -->
        <div
          v-else-if="item.kind === 'timeout_warn'"
          class="flex flex-col justify-between gap-2 rounded-xl border border-l-[3px] border-l-destructive bg-background p-3"
        >
          <div class="flex flex-col gap-1">
            <div class="flex items-center justify-between gap-2 text-xs">
              <span class="flex items-center gap-1.5">
                <span class="rounded-full bg-destructive/12 px-2 py-0.5 text-[11px] font-medium text-destructive">
                  {{ $t("超时预警") }} · {{ item.graceText }}
                </span>
                <strong class="font-mono">#{{ item.run.thread_no }} / {{ item.run.handle }}</strong>
              </span>
              <span class="text-[11px] text-muted-foreground">{{ runTimeLabel(item.run, now) }}</span>
            </div>
            <p class="at-wrap m-0 text-xs">
              <strong>{{ item.run.title }}</strong>
              <template v-if="item.run.progress"> — {{ item.run.progress }}</template>
            </p>
          </div>
          <div class="flex flex-wrap items-center gap-1.5 pt-0.5">
            <button type="button" class="h-7 rounded-md border bg-panel px-2.5 text-xs hover:bg-raised" @click="emit('openRun', item.run)">
              {{ $t("查看输出 / 发消息") }}
            </button>
            <button type="button" class="h-7 rounded-md border border-destructive/30 bg-panel px-2.5 text-xs text-destructive hover:bg-destructive/10" @click="emit('cancelRun', item.run)">
              {{ $t("取消") }}
            </button>
          </div>
        </div>

        <!-- Interrupted run -->
        <div
          v-else-if="item.kind === 'interrupted'"
          class="flex flex-col justify-between gap-2 rounded-xl border border-l-[3px] border-l-[hsl(var(--warn))] bg-background p-3"
        >
          <div class="flex flex-col gap-1">
            <div class="flex items-center justify-between gap-2 text-xs">
              <span class="flex items-center gap-1.5">
                <span class="rounded-full bg-[hsl(var(--warn)/0.14)] px-2 py-0.5 text-[11px] font-medium text-[hsl(var(--warn))]">
                  {{ $t("中断恢复中 ({n}/1)", { n: item.run.attempts }) }}
                </span>
                <strong class="font-mono">#{{ item.run.thread_no }} / {{ item.run.handle }}</strong>
              </span>
              <span class="font-mono text-[11px] text-muted-foreground">{{ item.run.node_name }}</span>
            </div>
            <p class="at-wrap m-0 text-xs text-muted-foreground">{{ item.run.progress || item.run.title }}</p>
          </div>
          <div class="flex items-center gap-1.5 pt-0.5">
            <button type="button" class="h-7 rounded-md border bg-panel px-2.5 text-xs hover:bg-raised" @click="emit('openRun', item.run)">
              {{ $t("查看恢复详情 →") }}
            </button>
          </div>
        </div>

        <!-- Queued run -->
        <div
          v-else-if="item.kind === 'queued'"
          class="flex flex-col justify-between gap-2 rounded-xl border border-l-[3px] border-l-muted-foreground/50 bg-background p-3"
        >
          <div class="flex flex-col gap-1">
            <div class="flex items-center justify-between gap-2 text-xs">
              <span class="flex items-center gap-1.5">
                <span class="rounded-full bg-raised px-2 py-0.5 text-[11px] font-medium text-muted-foreground">{{ $t("排队中") }}</span>
                <strong class="font-mono">#{{ item.run.thread_no }} / {{ item.run.handle }} ({{ item.run.def_name }})</strong>
              </span>
              <span class="text-[11px] text-muted-foreground">{{ runTimeLabel(item.run, now) }}</span>
            </div>
            <p class="at-wrap m-0 text-xs text-[hsl(var(--warn))]">{{ item.run.queue_reason || item.run.title }}</p>
          </div>
          <div class="flex flex-wrap items-center gap-1.5 pt-0.5">
            <button type="button" class="h-7 rounded-md border bg-panel px-2.5 text-xs hover:bg-raised" @click="emit('openRun', item.run, true)">
              {{ $t("补充指令 / 查看") }}
            </button>
            <button type="button" class="h-7 rounded-md border border-destructive/30 bg-panel px-2.5 text-xs text-destructive hover:bg-destructive/10" @click="emit('cancelRun', item.run)">
              {{ $t("取消排队") }}
            </button>
          </div>
        </div>
      </template>
    </div>
  </Panel>
</template>
