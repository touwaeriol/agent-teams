<script setup lang="ts">
// Phones: what is typed above the keyboard goes into the page's focused field as it is typed. The bar shows none of it (the
// page does not say whether that is a password), only what an input method still composes, which can be hidden by hand
// (not a password field: the browser would offer to save it for this site).
import { Eye, EyeOff, KeyboardOff } from "lucide-vue-next";
import { onMounted, ref } from "vue";
import { $t } from "@/i18n";
import { PRESS, TYPE_PAD, typedInBar } from "@/lib/browser/keys";
import type { ViewInput } from "@/lib/browser/wire";

const emit = defineEmits<{ send: [list: ViewInput[]]; close: [] }>();
const bar = ref<HTMLInputElement | null>(null);
const hidden = ref(false);
/** An input method's text being composed: the only text that shows. */
const composing = ref(false);
/** What stands in the bar goes to the page, and the bar is empty again. */
function flush() {
  composing.value = false;
  if (!bar.value || bar.value.value === TYPE_PAD) return;
  const list = typedInBar(bar.value.value);
  bar.value.value = TYPE_PAD;
  emit("send", list);
}
const sync = (e: Event) => ((e as InputEvent).isComposing ? (composing.value = true) : flush());
function press(key: keyof typeof PRESS) {
  flush();
  emit("send", [...PRESS[key]]);
}
function close() {
  flush();
  emit("close");
}
defineExpose({ flush });
onMounted(() => {
  bar.value!.value = TYPE_PAD;
  bar.value!.focus({ preventScroll: true });
});
const TOOL = "flex size-10 shrink-0 items-center justify-center rounded-lg text-foreground/80 active:bg-raised [&_svg]:size-5";
</script>

<template>
  <form class="flex shrink-0 items-center gap-1 border-t bg-panel px-2.5 py-2" data-browser-type @submit.prevent="press('enter')">
    <span class="relative min-w-0 flex-1">
      <input
        ref="bar"
        type="text"
        :aria-label="$t('输入到网页')"
        autocomplete="off"
        autocorrect="off"
        autocapitalize="off"
        spellcheck="false"
        enterkeyhint="go"
        :class="['h-10 w-full rounded-lg border border-input bg-panel pl-3 pr-10 text-base outline-none focus:border-info', hidden && composing && '[-webkit-text-security:disc]']"
        @input="sync"
        @compositionend="sync"
      />
      <span v-if="!composing" class="pointer-events-none absolute inset-y-0 left-4 right-10 flex items-center truncate text-base text-muted-foreground" aria-hidden="true">{{ $t("先点网页里的输入框") }}</span>
      <button type="button" :aria-label="hidden ? $t('显示文字') : $t('隐藏文字')" :aria-pressed="hidden" class="absolute inset-y-0 right-0 flex w-10 items-center justify-center text-muted-foreground" data-type-hide @pointerdown.prevent @click="hidden = !hidden">
        <EyeOff v-if="hidden" class="size-[18px]" :stroke-width="1.8" /><Eye v-else class="size-[18px]" :stroke-width="1.8" />
      </button>
    </span>
    <button type="button" class="inline-flex h-10 shrink-0 items-center rounded-lg border border-input bg-panel px-3 text-[13px]" data-type-next @pointerdown.prevent @click="press('tab')">{{ $t("下一项") }}</button>
    <button type="button" :aria-label="$t('收起键盘')" :class="TOOL" data-type-close @click="close"><KeyboardOff :stroke-width="1.8" /></button>
  </form>
</template>
