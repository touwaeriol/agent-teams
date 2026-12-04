<script setup lang="ts">
/** The bar above the message box of a resolved or archived thread, with 重新打开 / 取消归档 (threadLifecycle: toast, 撤销, one run per double click). */
import { Archive, CircleCheck } from "lucide-vue-next";
import type { ThreadView } from "@/api/views";
import { useThreadLifecycle } from "../threadLifecycle";
import type { ClosedBar } from "./detail";

const props = defineProps<{ thread: ThreadView; bar: ClosedBar; sub?: string | null }>();
const life = useThreadLifecycle(() => props.thread);
</script>

<template>
  <div class="mb-2 flex items-center gap-2.5 rounded-xl border bg-background px-3 py-2" :data-closed-bar="bar.kind">
    <component :is="bar.kind === 'done' ? CircleCheck : Archive" class="size-4 shrink-0 text-muted-foreground" :stroke-width="1.8" aria-hidden="true" />
    <div class="min-w-0 flex-1 leading-snug">
      <p class="text-[13px] text-foreground">{{ bar.title }}</p>
      <p v-if="sub ?? bar.sub" class="text-xs text-muted-foreground">{{ sub ?? bar.sub }}</p>
    </div>
    <el-button size="small" class="shrink-0" :disabled="life.pending.value" @click="life.run(bar.step)">{{ bar.action }}</el-button>
  </div>
</template>
