<script setup lang="ts">
// The floating save bar (#131): a pill at the bottom right on wide screens; on a phone a full-width bar stuck to the
// bottom of the page's scroller (above the tab bar). It floats over the page wherever it is scrolled to; the page shows
// it only while the draft has edits.
import { $t } from "@/i18n";
import Spinner from "@/components/common/Spinner.vue";

defineProps<{ count: number; canSave: boolean; pending: boolean }>();
const emit = defineEmits<{ save: []; discard: [] }>();
</script>

<template>
  <div
    class="fixed bottom-[calc(env(safe-area-inset-bottom)+1rem)] right-4 z-30 flex items-center gap-2 rounded-full border bg-popover py-1.5 pl-4 pr-1.5 text-[13px] shadow-lg single:sticky single:inset-x-0 single:bottom-0 single:mt-4 single:justify-between single:rounded-none single:border-x-0 single:border-b-0 single:px-4 single:pb-[calc(env(safe-area-inset-bottom)+0.625rem)] single:pt-2.5"
    role="status"
    data-unsaved
  >
    <span>{{ $t("有未保存的更改") }}<template v-if="count > 0"> · {{ $t("{n} 个岗位", { n: count }) }}</template></span>
    <span class="flex items-center gap-2">
      <el-button text size="small" class="!ml-0 single:!h-[38px]" @click="emit('discard')">{{ $t("放弃") }}</el-button>
      <el-button type="primary" size="small" round class="!ml-0 single:!h-[38px] single:!px-5" :disabled="!canSave" @click="emit('save')">
        <Spinner v-if="pending" /> {{ $t("保存") }}
      </el-button>
    </span>
  </div>
</template>
