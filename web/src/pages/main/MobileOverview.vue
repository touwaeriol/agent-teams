<script setup lang="ts">
// Phones: the project overview (OverviewPane) in a sheet over the chat, open while ?sheet=threads|library|schedules
// is in the address (a deep link opens it at the medium detent). Closing it (✕, a drag down, Esc, Android back)
// asks the board to leave the query; the board hiding under a thread page only hides it (no `close`).
import { $t } from "@/i18n";
import { computed, ref, watch } from "vue";
import AdaptiveSheet from "@/components/common/AdaptiveSheet.vue";
import type { OverviewTab } from "@/lib/overviewTab";
import OverviewPane from "./OverviewPane.vue";

const props = withDefaults(defineProps<{ pid: string; tab: OverviewTab | null; title?: string; active?: boolean }>(), { title: undefined, active: true });
const emit = defineEmits<{ tab: [tab: OverviewTab]; close: [] }>();
/** The last tab, kept while the sheet slides away after the query is gone. */
const shown = ref<OverviewTab>(props.tab ?? "threads");
watch(() => props.tab, (t) => t && (shown.value = t));
const open = computed({ get: () => props.tab !== null && props.active, set: (v) => !v && emit("close") });
const pick = (t: OverviewTab) => emit("tab", t);
</script>

<template>
  <AdaptiveSheet v-model:open="open" :title="title" :aria-label="$t('项目概览')" sheet-class="at-sheet-flush">
    <OverviewPane :pid="pid" variant="sheet" :tab="shown" :active="open" @update:tab="pick" />
  </AdaptiveSheet>
</template>
