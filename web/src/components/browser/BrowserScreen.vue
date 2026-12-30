<script setup lang="ts">
/** The picture over the whole screen (phones, narrow windows). It is the layer on top: the system's back closes it first. */
import { X } from "lucide-vue-next";
import { onBeforeUnmount } from "vue";
import IconButton from "@/components/common/IconButton.vue";
import { $t } from "@/i18n";
import { pushOverlay } from "@/lib/overlay";
import BrowserPane from "./BrowserPane.vue";

defineProps<{ cid: string; at: string; phone: boolean }>();
const emit = defineEmits<{ select: [key: string]; close: [] }>();
onBeforeUnmount(pushOverlay(() => emit("close")));
</script>

<template>
  <div class="at-float fixed inset-0 flex flex-col bg-panel pl-[var(--safe-left)] pr-[var(--safe-right)] pt-[var(--safe-top)]" data-browser-layer data-browser-page @keydown.stop>
    <BrowserPane class="min-h-0 flex-1" :cid="cid" :at="at" :phone="phone" @select="(k) => emit('select', k)" @close="emit('close')">
      <template v-if="!phone" #controls><IconButton :label="$t('收起画面')" data-browser-close @click="emit('close')"><X :stroke-width="1.8" /></IconButton></template>
    </BrowserPane>
  </div>
</template>
