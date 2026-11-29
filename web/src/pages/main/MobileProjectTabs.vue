<script setup lang="ts">
// Phones: 统筹 / 讨论串 under the project header. 讨论串 opens the project overview sheet (MobileOverview)
// and says how many threads wait on the user.
import { $t } from "@/i18n";
import { computed } from "vue";
import type { ThreadView } from "@/api/views";
import { waitingSummary } from "./logic";

const props = defineProps<{ threads: ThreadView[] }>();
const emit = defineEmits<{ threads: [] }>();
const waiting = computed(() => waitingSummary(props.threads).count);
</script>

<template>
  <div role="tablist" class="mx-4 mb-2 mt-2 grid grid-cols-2 rounded-[10px] bg-raised p-[3px] md:hidden">
    <button type="button" role="tab" aria-selected="true" class="h-[34px] rounded-lg bg-panel text-sm font-semibold shadow-[0_1px_2px_rgba(0,0,0,.08)]">{{ $t("统筹") }}</button>
    <button type="button" role="tab" aria-selected="false" class="h-[34px] rounded-lg text-sm text-[#3A3833]" @click="emit('threads')">
      {{ $t("讨论串") }}<span v-if="waiting > 0" class="font-semibold text-[#C2570C]"> · {{ $t("{n} 等你", { n: waiting }) }}</span>
    </button>
  </div>
</template>
