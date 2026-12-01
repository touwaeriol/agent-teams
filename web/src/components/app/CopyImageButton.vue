<script setup lang="ts">
import { $t } from "@/i18n";
/** 复制图片: puts the image at `src` on the clipboard as PNG (lib/copyImage.ts) and toasts the result. */
import { ref } from "vue";
import { Copy } from "lucide-vue-next";
import { copyImageWithToast } from "@/lib/copyImage";

const props = defineProps<{ src: string }>();
const busy = ref(false);
async function copy() {
  if (busy.value) return;
  busy.value = true;
  await copyImageWithToast(props.src);
  busy.value = false;
}
</script>

<template>
  <button type="button" :aria-label="$t('复制图片')" :title="$t('复制图片')" :disabled="busy" data-copy-image @click.stop="copy">
    <slot><Copy class="size-3" :stroke-width="2.5" /></slot>
  </button>
</template>
