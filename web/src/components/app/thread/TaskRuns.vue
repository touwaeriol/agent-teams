<script setup lang="ts">
/** Execution runs: subagent runs, members, and scheduled wakeups — one row each, opening the existing detail dialogs. */
import { Bot, ChevronRight, Clock, Users } from "lucide-vue-next";
import { computed, provide, ref } from "vue";
import { useAgents, useThreadSchedules } from "@/api/queries";
import type { ThreadView } from "@/api/views";
import { countsLine, runBusy, runCounts } from "@/components/app/agents/agents";
import SchedulesDialog from "@/components/app/schedules/SchedulesDialog.vue";
import WakeupList from "@/components/app/schedules/WakeupList.vue";
import { WAKEUP_NOW } from "@/components/app/schedules/wakeups";
import type { ThreadViewId } from "@/components/app/threadMenu";
import AdaptiveSheet from "@/components/common/AdaptiveSheet.vue";
import { $t } from "@/i18n";
import { workingHere } from "@/lib/live";
import { activeWakeups } from "@/lib/schedules";
import { reminderLabel } from "@/lib/threadList";
import { useNow } from "@/lib/useNow";
import { nodeText } from "./task";

const props = defineProps<{ pid: string; thread: ThreadView }>();
const emit = defineEmits<{ view: [view: ThreadViewId] }>();
const agents = useAgents(() => props.thread.id);
const runs = computed(() => agents.data.value?.items ?? []);
const busy = computed(() => runs.value.filter(runBusy));
const schedules = useThreadSchedules(() => props.pid, () => props.thread.no);
const wakeups = computed(() => activeWakeups(Array.isArray(schedules.data.value) ? schedules.data.value : []));
const now = useNow(() => wakeups.value.length > 0);
provide(WAKEUP_NOW, now);
const sheet = ref(false);
const manage = ref(false);

const rows = computed(() => {
  const working = props.thread.members.filter(workingHere).length;
  const next = wakeups.value[0];
  return [
    {
      id: "agents",
      icon: Bot,
      name: $t("子代理"),
      text: runs.value.length ? countsLine(runCounts(runs.value)) : $t("还没派出"),
      sub: busy.value.map((r) => r.title || r.handle).slice(0, 2).join("、"),
      open: () => emit("view", "agents"),
    },
    {
      id: "members",
      icon: Users,
      name: $t("成员"),
      text: working ? $t("{total} 人，{working} 人在忙", { total: props.thread.members.length, working }) : $t("{total} 人", { total: props.thread.members.length }),
      sub: nodeText(props.thread),
      open: () => emit("view", "members"),
    },
    ...(next
      ? [
          {
            id: "wakeups",
            icon: Clock,
            name: $t("定时唤醒"),
            text: next.next_run_at ? reminderLabel(next.next_run_at, now.value) : $t("{n} 个", { n: wakeups.value.length }),
            sub: next.name,
            open: () => (sheet.value = true),
          },
        ]
      : []),
  ];
});

function openManage() {
  sheet.value = false;
  manage.value = true;
}
</script>

<template>
  <section class="flex flex-col gap-2" data-task-runs>
    <h2 class="text-[13px] font-medium text-muted-foreground">{{ $t("执行过程") }}</h2>
    <div class="divide-y overflow-hidden rounded-xl border bg-panel">
      <button v-for="r in rows" :key="r.id" type="button" class="flex min-h-11 w-full items-center gap-3 px-3.5 py-2 text-left text-sm hover:bg-raised/50" :data-open="r.id" @click="r.open">
        <component :is="r.icon" class="size-[18px] shrink-0 text-muted-foreground" :stroke-width="1.8" aria-hidden="true" />
        <span class="shrink-0">{{ r.name }}</span>
        <span class="shrink-0 text-[13px] text-muted-foreground">{{ r.text }}</span>
        <span class="min-w-0 flex-1 truncate text-right text-xs text-muted-foreground">{{ r.sub }}</span>
        <ChevronRight class="size-4 shrink-0 text-muted-foreground" :stroke-width="1.8" aria-hidden="true" />
      </button>
    </div>
    <AdaptiveSheet v-model:open="sheet" :title="$t('定时唤醒')">
      <WakeupList :pid="pid" :items="wakeups" :tasks="false" @manage="openManage" />
    </AdaptiveSheet>
    <SchedulesDialog v-if="manage" v-model:open="manage" :pid="pid" />
  </section>
</template>
