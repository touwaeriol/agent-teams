<script setup lang="ts">
/** A sub-agent's browser tab on its card; `mark`: a pill for the one-line row of phones, which opens the picture instead of the run. */
import { Globe } from "lucide-vue-next";
import { computed } from "vue";
import { useBrowsers } from "@/api/queries";
import { $t } from "@/i18n";
import { lookOf, tabOf, tabTitle } from "@/lib/browser/browsers";
import BrowserCard from "./BrowserCard.vue";
import { useOpenBrowser } from "./viewer";

const props = defineProps<{ cid: string; pid: string; handle: string; mark?: boolean }>();
const { data } = useBrowsers(() => props.cid);
const at = computed(() => tabOf(data.value, props.handle));
const look = computed(() => at.value && lookOf(at.value.browser, at.value.tab));
const { open } = useOpenBrowser();
</script>

<template>
  <template v-if="at && look">
    <button
      v-if="mark"
      type="button"
      :aria-label="$t('看标签页：{title}', { title: tabTitle(at.tab) })"
      :class="['tap-area inline-flex h-7 shrink-0 items-center gap-1 rounded-full border px-2 text-[11px]', look.tone]"
      data-browser-mark
      @pointerdown.stop
      @keydown.enter.stop
      @click.stop="open({ cid, pid, key: at.tab.id })"
    >
      <Globe class="size-3.5" :stroke-width="1.8" aria-hidden="true" />{{ look.label }}
    </button>
    <BrowserCard v-else :at="at" :cid="cid" :pid="pid" class="max-w-none rounded-lg" />
  </template>
</template>
