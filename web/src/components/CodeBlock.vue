<script setup lang="ts">
// A Markdown code block with a copy button (renderTree's `pre`): copies the code as written.
import { $t } from "@/i18n";
import { Check, Copy } from "lucide-vue-next";
import { ref } from "vue";
import { useCopy } from "@/lib/copy";
import { codeText } from "@/lib/publicDoc";

const pre = ref<HTMLPreElement | null>(null);
const { copied, copy } = useCopy();
</script>

<template>
  <div class="group relative">
    <pre ref="pre"><slot /></pre>
    <button
      type="button"
      :aria-label="copied ? $t('已复制') : $t('复制')"
      :title="copied ? $t('已复制') : $t('复制')"
      class="absolute right-1.5 top-1.5 flex size-8 items-center justify-center rounded-md border border-border bg-panel/90 text-muted-foreground opacity-80 hover:text-foreground group-hover:opacity-100"
      @click="copy(codeText(pre?.textContent ?? ''))"
    >
      <Check v-if="copied" class="size-4" />
      <Copy v-else class="size-4" />
    </button>
  </div>
</template>
