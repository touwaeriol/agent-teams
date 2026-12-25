<script setup lang="ts">
/** 交付物和 PR 的要点：每个 PR 一行、检查结果一行、最新几个交付物。更多的（合并队列、开 PR、全部文件）点开原来的弹窗。 */
import { ChevronRight, CircleAlert, CircleCheck, GitPullRequest, LoaderCircle } from "lucide-vue-next";
import { computed } from "vue";
import { useChecks, useThreadDeliverables } from "@/api/queries";
import type { ThreadView } from "@/api/views";
import DeliverableChip from "@/components/app/DeliverableChip.vue";
import { prLines } from "@/components/app/threadviews/delivery";
import { isLibraryDeliverable } from "@/lib/library";
import { deliveryOf, needsAcceptance } from "./task";

const props = defineProps<{ pid: string; thread: ThreadView }>();
const emit = defineEmits<{ all: [] }>();
const SHOWN = 3;
const list = useThreadDeliverables(() => props.pid, () => props.thread.no);
const items = computed(() => (list.data.value?.items ?? []).filter((d) => d.kind !== "pr" && isLibraryDeliverable(d)));
const prs = computed(() => (props.thread.pr_number || props.thread.repos?.length ? prLines(props.thread).filter((l) => l.what.startsWith("PR")) : []));
const checks = useChecks(() => props.thread.id);
/** 结束了或已经在等验收：没跑完的检查不再提。 */
const settled = computed(() => ["done", "failed", "archived"].includes(props.thread.status) || needsAcceptance(props.thread));
const check = computed(() => {
  const all = checks.data.value ?? [];
  if (!all.length) return null;
  const bad = all.filter((c) => c.status === "completed" && !["success", "neutral", "skipped"].includes(c.conclusion ?? ""));
  const going = all.filter((c) => c.status !== "completed");
  if (bad.length) return { icon: CircleAlert, tone: "text-bad", text: `${bad.length} 项检查没通过：${bad.map((c) => c.name).join("、")}` };
  if (going.length && settled.value) return null;
  if (going.length) return { icon: LoaderCircle, tone: "text-info", spin: true, text: `检查进行中，${all.length - going.length}/${all.length} 项通过` };
  return { icon: CircleCheck, tone: "text-ok", text: `${all.length} 项检查全部通过` };
});
const PR_TONE = (label: string) => (/合并$|已合并/.test(label) ? "text-ok" : /关闭|失败|冲突/.test(label) ? "text-bad" : "text-info");
const empty = computed(() => {
  if (["done", "failed", "archived"].includes(props.thread.status)) return "没有留下文件或 PR";
  return deliveryOf(props.thread).mode === "report" ? "做完后报告会出现在这里" : "还没有。设计稿、文档和 PR 会出现在这里";
});
const ROW = "flex min-h-10 w-full items-center gap-3 px-3.5 py-2 text-left text-sm";
</script>

<template>
  <section class="flex flex-col gap-2" data-task-results>
    <h2 class="flex items-center justify-between text-[13px] font-medium text-muted-foreground">
      <span>交付物和 PR</span>
      <button type="button" class="tap-area flex items-center gap-0.5 rounded text-xs font-normal hover:text-foreground" data-open-deliverables @click="emit('all')">{{ items.length > SHOWN ? `全部 ${items.length} 个` : "查看详情" }}<ChevronRight class="size-3.5" :stroke-width="1.8" /></button>
    </h2>
    <div class="divide-y overflow-hidden rounded-xl border bg-panel">
      <component :is="l.href ? 'a' : 'div'" v-for="l in prs" :key="l.key" :href="l.href" :target="l.href ? '_blank' : undefined" rel="noreferrer" :class="[ROW, l.href && 'hover:bg-raised/50']">
        <GitPullRequest class="size-[18px] shrink-0 text-muted-foreground" :stroke-width="1.8" aria-hidden="true" />
        <span class="min-w-0 flex-1 truncate">{{ l.what }} <span class="font-mono text-xs text-muted-foreground">{{ l.branch }}</span></span>
        <span :class="['shrink-0 text-xs', PR_TONE(l.look.label)]">{{ l.look.label.replace(/^PR #\d+\s*/, "") }}</span>
      </component>
      <div v-if="check" :class="ROW">
        <component :is="check.icon" :class="['size-[18px] shrink-0', check.tone, check.spin && 'animate-spin']" :stroke-width="1.8" aria-hidden="true" />
        <span class="min-w-0 flex-1 truncate">{{ check.text }}</span>
      </div>
      <div v-for="d in items.slice(0, SHOWN)" :key="d.id" class="px-1.5 py-1"><DeliverableChip :pid="pid" :item="d" plain /></div>
      <p v-if="!prs.length && !check && !items.length" class="px-3.5 py-3 text-[13px] text-muted-foreground">{{ empty }}</p>
    </div>
  </section>
</template>
