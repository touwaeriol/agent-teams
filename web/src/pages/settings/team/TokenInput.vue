<script setup lang="ts">
// A token count typed as text ("256k", "1.2M", "600000"), never type=number: the browser's own checks would block
// the page's form without a word. Unreadable text is NaN in the model and compactProblem says why next to it.
// The text is kept while it reads as the model's value; a change from outside (放弃) shows the short form.
import { ref, watch } from "vue";
import { parseTokens, tokenText } from "@/lib/compact";
import { cn } from "@/lib/utils";

defineProps<{ placeholder?: string; tone?: "bad" | "warn"; class?: string }>();
const value = defineModel<number | null | undefined>({ required: true });
const text = ref(tokenText(value.value));
watch(value, (v) => !Object.is(parseTokens(text.value), v ?? null) && (text.value = tokenText(v)));
function input(v: string) {
  text.value = v;
  value.value = parseTokens(v);
}
const RING = { bad: "[&_.el-input__wrapper]:!shadow-[0_0_0_1px_hsl(var(--bad))_inset]", warn: "[&_.el-input__wrapper]:!shadow-[0_0_0_1px_hsl(var(--warn))_inset]" };
</script>

<template>
  <el-input :model-value="text" inputmode="decimal" autocomplete="off" :placeholder="placeholder" :class="cn('at-mono', tone && RING[tone], $props.class)" data-token-input @update:model-value="input">
    <template #suffix><span class="text-xs text-muted-foreground">tokens</span></template>
  </el-input>
</template>
