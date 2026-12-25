<script setup lang="ts">
/** 交付方式：等我验收 · 按“功能开发”流程。点“改”只改这一个任务。 */
import { Check, ChevronDown } from "lucide-vue-next";
import { computed, ref } from "vue";
import { useWorkflows } from "@/api/queries";
import type { ThreadView } from "@/api/views";
import { toast } from "@/lib/toast";
import { DELIVERY, taskDelivery, type Delivery } from "../plan";
import { deliveryOf } from "./task";

const props = defineProps<{ thread: ThreadView }>();
const flows = useWorkflows();
const flowIds = computed(() => Object.fromEntries((flows.data.value?.workflows ?? []).map((f) => [f.name, f.id])));
const info = computed(() => deliveryOf(props.thread, flowIds.value));
const ended = computed(() => ["done", "failed", "archived"].includes(props.thread.status));
const MODES: Delivery[] = ["manual", "auto", "pr", "report"];
const open = ref(false);
function pick(mode: Delivery) {
  open.value = false;
  if (mode === "follow") delete taskDelivery[props.thread.no];
  else taskDelivery[props.thread.no] = mode;
  toast.success(mode === "follow" ? "已改回跟着流程走" : "已改，只影响这个任务");
}
const ROW = "flex w-full items-start gap-2 rounded-lg px-2.5 py-2 text-left hover:bg-raised";
</script>

<template>
  <span class="flex flex-wrap items-center gap-x-1.5">
    <span>{{ info.label }}</span>
    <span class="text-muted-foreground">· {{ info.from }}</span>
    <el-popover v-if="!ended" v-model:visible="open" trigger="click" placement="bottom-start" :width="290" :show-arrow="false" popper-class="!p-1.5 !rounded-xl">
      <template #reference>
        <button type="button" class="tap-area inline-flex items-center gap-0.5 rounded-md px-1 text-[13px] text-muted-foreground hover:bg-raised hover:text-foreground" aria-label="改交付方式" data-change-delivery>改<ChevronDown class="size-3" :stroke-width="2" /></button>
      </template>
      <p class="px-2.5 pb-1 pt-1.5 text-xs text-muted-foreground">只改这个任务，不动流程图</p>
      <button v-for="m in MODES" :key="m" type="button" :class="ROW" :aria-pressed="info.mode === m" @click="pick(m)">
        <span class="min-w-0 flex-1">
          <span class="block text-[13px] font-medium text-foreground">{{ DELIVERY[m].label }}</span>
          <span class="block text-xs leading-5 text-muted-foreground">{{ DELIVERY[m].hint }}</span>
        </span>
        <Check v-if="info.mode === m" class="mt-0.5 size-4 shrink-0 text-foreground" :stroke-width="2" />
      </button>
      <button v-if="info.own" type="button" :class="[ROW, 'mt-1 border-t text-[13px]']" @click="pick('follow')">改回跟着流程走</button>
    </el-popover>
  </span>
</template>
