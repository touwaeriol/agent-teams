<script setup lang="ts">
// One wake-up in the timer panel: name (and its rule if recurring), time left, then when, whom it
// wakes, its task and who set it. ✕ turns the row into 确定取消？ 取消 / 保留.
import { $t } from "@/i18n";
import { AlarmClock, X } from "lucide-vue-next";
import { computed, inject, ref } from "vue";
import type { ScheduleView } from "@/api/views";
import { formatDateTime } from "@/lib/library";
import { countdown, describeSchedule, scheduleCreator, scheduleTarget, wakeupPhase } from "@/lib/schedules";
import { cn } from "@/lib/utils";
import { WAKEUP_NOW } from "./wakeups";

const props = defineProps<{ item: ScheduleView; confirming: boolean; removing: boolean; tasks: boolean }>();
const emit = defineEmits<{ ask: []; keep: []; remove: []; task: [] }>();
const now = inject(WAKEUP_NOW, ref(Date.now()));
const phase = computed(() => wakeupPhase(props.item, now.value));
const LEFT = { due: $t("已到点 · 正在唤醒…"), waiting: $t("已到点 · 等待结果") } as const;
const left = computed(() => {
  const p = phase.value;
  if (p === "due" || p === "waiting") return LEFT[p];
  // No next run: a recurring one already shows its rule beside the name.
  if (p === "none") return props.item.kind === "cron" ? "" : describeSchedule(props.item);
  return countdown(Date.parse(props.item.next_run_at ?? "") - now.value);
});
const s = computed(() => props.item);
/** A member's row names the member (the task gets its own, clickable part); the lead is this thread's. */
const whom = computed(() => (s.value.target === "member" ? (s.value.employee ?? $t("员工")) : s.value.target === "lead" ? $t("组长") : scheduleTarget(s.value)));
const task = computed(() => (s.value.task_id ? $t("#{no} 旧任务 {id}", { no: s.value.thread_no ?? "", id: s.value.task_id }) : ""));
const LINK = "rounded text-[#B4530B] hover:underline focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring dark:text-[#F0A06B]";
</script>

<template>
  <li :class="cn('grid grid-cols-[16px_1fr_auto] gap-x-2.5 px-3.5 py-2', phase !== 'pending' && phase !== 'none' && 'bg-[#FFF9F4] dark:bg-[#F0A06B]/10')" :data-phase="phase" data-wakeup-row>
    <AlarmClock class="mt-[3px] size-3.5 text-muted-foreground" :stroke-width="1.8" />
    <div class="min-w-0">
      <p class="flex min-w-0 items-center gap-1.5 text-[13.5px]">
        <span class="truncate font-medium" :title="item.name">{{ item.name }}</span>
        <span v-if="item.kind === 'cron'" class="shrink-0 rounded-md bg-raised px-1.5 text-[11.5px] leading-5 text-muted-foreground">{{ describeSchedule(item) }}</span>
        <span
          :class="cn('ml-auto shrink-0 pl-2 text-[12.5px] tabular-nums', phase === 'pending' ? 'text-foreground' : phase === 'none' ? 'text-muted-foreground' : 'font-medium text-[#B4530B] dark:text-[#F0A06B]')"
          data-wakeup-left
        >
          {{ left }}
        </span>
      </p>
      <p class="mt-0.5 text-xs leading-5 text-muted-foreground">
        <template v-if="item.next_run_at">{{ formatDateTime(item.next_run_at) }} · </template>
        {{ $t("唤醒 {s}", { s: whom }) }}
        <template v-if="task">
          ·
          <button v-if="tasks" type="button" :class="LINK" data-wakeup-task @click="emit('task')">{{ task }}</button>
          <span v-else>{{ task }}</span>
        </template>
        · {{ $t("{s}设置", { s: scheduleCreator(item) }) }}
      </p>
    </div>
    <button
      type="button"
      :aria-label="$t('取消 {name}', { name: item.name })"
      :title="$t('取消 {name}', { name: item.name })"
      class="-mt-0.5 flex size-6 items-center justify-center rounded-md text-muted-foreground hover:bg-raised hover:text-foreground"
      @click="emit('ask')"
    >
      <X class="size-3.5" :stroke-width="1.8" />
    </button>
    <div v-if="confirming" class="col-start-2 col-end-4 mt-1.5 flex items-center gap-2 rounded-lg bg-raised px-2 py-1.5 text-xs" data-wakeup-confirm>
      <span class="flex-1 text-muted-foreground">{{ $t("确定取消？") }}</span>
      <el-button size="small" type="danger" :loading="removing" @click="emit('remove')">{{ $t("取消") }}</el-button>
      <el-button size="small" class="!ml-0" @click="emit('keep')">{{ $t("保留") }}</el-button>
    </div>
  </li>
</template>
