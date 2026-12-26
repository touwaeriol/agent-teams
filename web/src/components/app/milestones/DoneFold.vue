<script setup lang="ts">
// 还有 N 个已完成: the row under a list folded to its latest finished tasks (taskSelect.foldDone), and folding it again.
import { $t } from "@/i18n";
import { ChevronDown } from "lucide-vue-next";
import { cn } from "@/lib/utils";

defineProps<{ hidden: number }>();
const unfolded = defineModel<boolean>({ required: true });
</script>

<template>
  <button
    type="button"
    :aria-expanded="unfolded"
    class="flex w-full items-center gap-2 py-2 pl-[15px] pr-3.5 text-left text-xs text-muted-foreground transition-colors hover:bg-raised/60 hover:text-foreground"
    data-done-fold
    @click="unfolded = !unfolded"
  >
    <ChevronDown :class="cn('size-3.5 transition-transform duration-150', unfolded && 'rotate-180')" :stroke-width="1.8" />{{ unfolded ? $t("只看最近完成的") : $t("还有 {n} 个已完成", { n: hidden }) }}
  </button>
</template>
