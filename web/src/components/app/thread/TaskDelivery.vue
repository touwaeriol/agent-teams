<script setup lang="ts">
/** Task delivery rule ("等我验收 · 按“功能开发”流程"): changing it calls PATCH /api/threads/{tid} for this task only. */
import { Check, ChevronDown } from "lucide-vue-next";
import { computed, ref } from "vue";
import { threads as threadActions } from "@/api/actions";
import { useAction } from "@/api/mutations";
import { threadKeys, waitingKeys } from "@/api/queries";
import type { ThreadView } from "@/api/views";
import { $t } from "@/i18n";
import { toast } from "@/lib/toast";
import { DELIVERY_MODES, DELIVERY_OPTIONS, deliveryOf, type DeliveryMode } from "./task";

const props = defineProps<{ thread: ThreadView }>();
const info = computed(() => deliveryOf(props.thread));
const ended = computed(() => ["done", "failed", "archived"].includes(props.thread.status));
const open = ref(false);
const resetLabel = computed(() => (info.value.hasFlowRule ? $t("改回跟着流程走") : $t("改回按项目默认")));

const update = useAction(
  (delivery: DeliveryMode | "") => threadActions.update(props.thread.id, { delivery }),
  {
    invalidate: () => [...threadKeys(props.thread.project_id, props.thread.id), ...waitingKeys(props.thread.project_id)],
    onSuccess: (_data, delivery) => {
      toast.success(delivery === "" ? (info.value.hasFlowRule ? $t("已改回跟着流程走") : $t("已改回按项目默认")) : $t("已改，只影响这个任务"));
    },
  },
);

function pick(mode: DeliveryMode | "") {
  open.value = false;
  if (mode !== "" && info.value.own && info.value.mode === mode) return;
  update.mutate(mode);
}

const ROW = "flex w-full items-start gap-2 rounded-lg px-2.5 py-2 text-left hover:bg-raised";
</script>

<template>
  <span class="flex flex-wrap items-center gap-x-1.5">
    <span>{{ info.label }}</span>
    <span class="text-muted-foreground">· {{ info.from }}</span>
    <el-popover v-if="!ended" v-model:visible="open" trigger="click" placement="bottom-start" :width="290" :show-arrow="false" popper-class="!p-1.5 !rounded-xl">
      <template #reference>
        <button
          type="button"
          :disabled="update.isPending.value"
          class="tap-area inline-flex items-center gap-0.5 rounded-md px-1 text-[13px] text-muted-foreground hover:bg-raised hover:text-foreground disabled:opacity-50"
          :aria-label="$t('改交付方式')"
          data-change-delivery
        >
          {{ $t("改") }}<ChevronDown class="size-3" :stroke-width="2" />
        </button>
      </template>
      <p class="px-2.5 pb-1 pt-1.5 text-xs text-muted-foreground">{{ $t("只改这个任务，不动流程图") }}</p>
      <button v-for="m in DELIVERY_MODES" :key="m" type="button" :class="ROW" :aria-pressed="info.mode === m" :data-delivery-option="m" @click="pick(m)">
        <span class="min-w-0 flex-1">
          <span class="block text-[13px] font-medium text-foreground">{{ DELIVERY_OPTIONS[m].label }}</span>
          <span class="block text-xs leading-5 text-muted-foreground">{{ DELIVERY_OPTIONS[m].hint }}</span>
        </span>
        <Check v-if="info.mode === m" class="mt-0.5 size-4 shrink-0 text-foreground" :stroke-width="2" />
      </button>
      <button v-if="info.own" type="button" :class="[ROW, 'mt-1 border-t text-[13px]']" data-delivery-reset @click="pick('')">{{ resetLabel }}</button>
    </el-popover>
  </span>
</template>
