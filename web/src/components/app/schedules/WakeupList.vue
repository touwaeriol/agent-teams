<script setup lang="ts">
// The timer panel's body, shared by the popover and the phone drawer: 定时器 N 个 with 管理全部,
// then the rows (scrolling inside). One row at a time asks before it is cancelled.
import { $t } from "@/i18n";
import { ref } from "vue";
import { schedules as scheduleActions } from "@/api/actions";
import { useAction } from "@/api/mutations";
import { keys } from "@/api/queries";
import type { ScheduleView } from "@/api/views";
import WakeupRow from "./WakeupRow.vue";

const props = defineProps<{ pid: string; items: ScheduleView[]; tasks: boolean }>();
const emit = defineEmits<{ task: []; manage: [] }>();
const confirming = ref<string | null>(null);
const remove = useAction((id: string) => scheduleActions.remove(id), { invalidate: () => [keys.schedules(props.pid)], success: $t("已取消") });
</script>

<template>
  <div class="flex min-h-0 flex-col" data-wakeup-list>
    <div class="flex shrink-0 items-center justify-between border-b px-3.5 py-2.5 text-[13px]">
      <span class="font-semibold">{{ $t("定时器 {n} 个", { n: items.length }) }}</span>
      <button type="button" class="rounded px-1 text-xs text-muted-foreground hover:text-foreground" data-wakeup-manage @click="emit('manage')">{{ $t("管理全部") }}</button>
    </div>
    <ul class="scroll-thin min-h-0 flex-1 overflow-y-auto py-1">
      <WakeupRow
        v-for="s in items"
        :key="s.id"
        :item="s"
        :tasks="tasks"
        :confirming="confirming === s.id"
        :removing="remove.isPending.value"
        @ask="confirming = s.id"
        @keep="confirming = null"
        @remove="remove.mutate(s.id)"
        @task="emit('task')"
      />
    </ul>
  </div>
</template>
