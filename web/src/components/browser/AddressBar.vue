<script setup lang="ts">
// The address of the page on screen: read as people do, whole while it is edited.
import { ArrowLeft, ArrowRight, Lock, RotateCw } from "lucide-vue-next";
import { computed, ref, watch } from "vue";
import IconButton from "@/components/common/IconButton.vue";
import { $t } from "@/i18n";
import { isBlank, shortUrl, typedUrl } from "@/lib/browser/browsers";
import type { ViewInput, ViewState } from "@/lib/browser/wire";
import { toast } from "@/lib/toast";

const props = defineProps<{ url: string; page: ViewState | null; readonly?: boolean; /** Back, forward and reload are elsewhere (phones). */ bare?: boolean }>();
const emit = defineEmits<{ send: [m: ViewInput] }>();
const text = ref("");
const typing = ref(false);
const el = ref<HTMLInputElement | null>(null);
const whole = computed(() => (isBlank(props.url) ? "" : props.url));
watch(() => props.url, () => typing.value || (text.value = shortUrl(props.url)), { immediate: true });
function focus() {
  typing.value = true;
  text.value = whole.value;
  requestAnimationFrame(() => el.value?.select());
}
function blur() {
  typing.value = false;
  text.value = shortUrl(props.url);
}
function go() {
  const url = typedUrl(text.value);
  if (!url) return void (text.value.trim() && toast.error($t("网址不对")));
  emit("send", { type: "navigate", url });
  el.value?.blur();
}
defineExpose({ focus: () => el.value?.focus({ preventScroll: true }) });
</script>

<template>
  <form class="flex h-10 shrink-0 items-center gap-0.5 border-b bg-panel px-2" data-browser-address @submit.prevent="go">
    <template v-if="!bare">
      <IconButton :label="$t('后退')" :disabled="!page?.canBack" class="disabled:opacity-35" data-browser-back @click="emit('send', { type: 'back' })"><ArrowLeft :stroke-width="1.8" /></IconButton>
      <IconButton :label="$t('前进')" :disabled="!page?.canForward" class="disabled:opacity-35" data-browser-forward @click="emit('send', { type: 'forward' })"><ArrowRight :stroke-width="1.8" /></IconButton>
      <IconButton :label="$t('刷新')" :disabled="!page" class="disabled:opacity-35" data-browser-reload @click="emit('send', { type: 'reload' })"><RotateCw :stroke-width="1.8" :class="['!size-[15px]', page?.loading && 'motion-on:animate-spin']" /></IconButton>
    </template>
    <label class="flex h-7 min-w-0 flex-1 items-center gap-2 rounded-lg bg-raised px-2.5 text-xs ring-info focus-within:bg-panel focus-within:ring-1">
      <Lock v-if="!typing && url.startsWith('https:')" class="size-3 shrink-0 text-muted-foreground" :stroke-width="2" aria-hidden="true" />
      <input ref="el" v-model="text" :readonly="readonly" :aria-label="$t('网址')" :placeholder="$t('输入网址')" autocomplete="off" autocapitalize="off" spellcheck="false" inputmode="url" enterkeyhint="go" class="min-w-0 flex-1 text-ellipsis bg-transparent outline-none max-md:text-base" data-browser-url @focus="focus" @blur="blur" />
    </label>
  </form>
</template>
