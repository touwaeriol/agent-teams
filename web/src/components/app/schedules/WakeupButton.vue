<script setup lang="ts">
/**
 * The timer pill of a thread or session (WakeupPill) and its panel (WakeupList): like the outline
 * button, it sits in the header from md up (a popover opening downward) and above the message box
 * on phones (a bottom drawer); each place renders it only at its own width, and not at all without
 * wake-ups. One clock ticks for the pill and the rows. A wake-up still due a minute after its time
 * fetches the list again once; 管理全部 opens the 定时任务 dialog.
 */
import { computed, provide, ref, watch } from "vue";
import { useQueryClient } from "@tanstack/vue-query";
import { keys, useThreadSchedules } from "@/api/queries";
import { useSubtreeActive } from "@/lib/active";
import { useIsMobile } from "@/lib/media";
import { activeWakeups, wakeupPhase } from "@/lib/schedules";
import { useNow } from "@/lib/useNow";
import SchedulesDialog from "./SchedulesDialog.vue";
import WakeupList from "./WakeupList.vue";
import WakeupPill from "./WakeupPill.vue";
import { WAKEUP_NOW } from "./wakeups";

/** `compact`: the pill without its countdown, for the narrow thread panel's header. */
const props = withDefaults(defineProps<{ pid: string; no: number; place?: "header" | "composer"; compact?: boolean; onTask?: () => void }>(), {
  place: "header",
  onTask: undefined,
});
const list = useThreadSchedules(() => props.pid, () => props.no);
const items = computed(() => activeWakeups(Array.isArray(list.data.value) ? list.data.value : []));
const now = useNow(() => items.value.length > 0);
provide(WAKEUP_NOW, now);

const phone = useIsMobile();
const here = computed(() => (props.place === "composer") === phone.value);
const active = useSubtreeActive();
const open = ref(false);
/** The panel stays mounted until the popover or drawer has finished closing, so it does not collapse while fading out. */
const shown = ref(false);
watch(open, (on) => on && (shown.value = true));
watch(active, (on) => !on && (open.value = false));
watch(() => items.value.length, (n) => !n && (open.value = false));

const manage = ref(false);
const manageMounted = ref(false);
function openManage() {
  open.value = false;
  manageMounted.value = manage.value = true;
}
function openTask() {
  open.value = false;
  props.onTask?.();
}

// No word from the server a minute after a run was due: fetch once more (each run once).
const qc = useQueryClient();
const refetched = new Set<string>();
const waiting = computed(() => items.value.filter((s) => wakeupPhase(s, now.value) === "waiting").map((s) => `${s.id}@${s.next_run_at}`));
watch(waiting, (runs) => {
  const fresh = runs.filter((r) => !refetched.has(r));
  if (!fresh.length) return;
  fresh.forEach((r) => refetched.add(r));
  void qc.invalidateQueries({ queryKey: keys.schedules(props.pid) });
});
</script>

<template>
  <template v-if="here && items.length">
    <WakeupPill v-if="phone" :items="items" place="composer" :aria-expanded="open" @click="open = true" />
    <el-popover v-else v-model:visible="open" :disabled="!active" trigger="click" placement="bottom-end" :width="360" :show-arrow="false" popper-class="!p-0 !rounded-xl overflow-hidden" @after-leave="shown = false">
      <template #reference>
        <WakeupPill :items="items" place="header" :compact="compact" :aria-expanded="open" />
      </template>
      <WakeupList v-if="shown" :pid="pid" :items="items" :tasks="Boolean(onTask)" class="max-h-[min(440px,60vh)]" @task="openTask" @manage="openManage" />
    </el-popover>
    <el-drawer v-if="phone && active" v-model="open" direction="btt" size="70%" append-to-body :with-header="false" class="!rounded-t-2xl" body-class="!p-0" @closed="shown = false">
      <div class="flex h-full flex-col">
        <div class="mx-auto mt-2 h-1 w-9 shrink-0 rounded bg-input" />
        <WakeupList v-if="shown" :pid="pid" :items="items" :tasks="Boolean(onTask)" class="min-h-0 flex-1" @task="openTask" @manage="openManage" />
      </div>
    </el-drawer>
  </template>
  <SchedulesDialog v-if="manageMounted" v-model:open="manage" :pid="pid" />
</template>
