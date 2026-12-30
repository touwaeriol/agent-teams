<script setup lang="ts">
// Phones and narrow windows: an employee needs the user's help. A card under the status bar, clear of the message box; the
// picture takes the screen only when it is tapped.
import { Globe, X } from "lucide-vue-next";
import { computed } from "vue";
import { useBrowsers } from "@/api/queries";
import { $t } from "@/i18n";
import { helpKind, helpLine, located } from "@/lib/browser/browsers";
import type { HelpRequest } from "@/lib/browser/requests";
import { useHelpNote } from "./useHelpNote";

const props = defineProps<{ request: HelpRequest }>();
const emit = defineEmits<{ go: []; close: [] }>();
const { data } = useBrowsers(() => props.request.cid);
const line = computed(() => helpLine(props.request, located(data.value).find((l) => l.tab.id === props.request.tab)));
const note = useHelpNote(() => props.request);
</script>

<template>
  <div class="at-float pointer-events-none fixed inset-x-0 top-[calc(var(--safe-top)+0.5rem)] flex justify-center px-2.5" role="status" data-browser-layer data-help-prompt>
    <div class="help-prompt pointer-events-auto flex w-full max-w-[440px] items-center gap-3 rounded-2xl border bg-popover p-2.5 pr-1.5 text-popover-foreground shadow-[0_10px_32px_-8px_rgba(0,0,0,0.35)]">
      <button type="button" class="flex min-w-0 flex-1 items-center gap-2.5 text-left" :aria-label="$t('{line}，打开画面', { line })" @click="emit('go')">
        <Globe class="ml-1 size-5 shrink-0 text-warn" :stroke-width="1.8" aria-hidden="true" />
        <span class="flex min-w-0 flex-col">
          <span class="line-clamp-3 text-sm font-medium leading-5">{{ line }}</span>
          <span v-if="note" class="truncate text-xs leading-[18px] text-muted-foreground" data-help-note>{{ note }}</span>
        </span>
      </button>
      <button type="button" class="h-9 shrink-0 rounded-lg bg-primary px-3.5 text-[13px] font-medium text-primary-foreground" data-help-go @click="emit('go')">{{ helpKind(request.what).go }}</button>
      <button type="button" :aria-label="$t('关闭提示')" class="-ml-2 flex size-9 shrink-0 items-center justify-center text-muted-foreground" data-help-close @click="emit('close')"><X class="size-4" :stroke-width="1.8" /></button>
    </div>
  </div>
</template>

<style scoped>
.help-prompt { animation: help-in 0.28s ease-out; }
@keyframes help-in { from { opacity: 0; transform: translateY(-16px); } }
html[data-motion="reduce"] .help-prompt { animation: none; }
</style>
