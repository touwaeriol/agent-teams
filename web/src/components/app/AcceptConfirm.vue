<script setup lang="ts">
// 验收通过 from a list (a swipe, a row's menu): asks first, for the merge cannot be undone.
import { $t } from "@/i18n";
import { useQueryClient } from "@tanstack/vue-query";
import { computed, shallowRef, watch } from "vue";
import type { ThreadView } from "@/api/views";
import ConfirmAction from "@/components/common/ConfirmAction.vue";
import { acceptThread } from "./threadLifecycle";

const target = defineModel<ThreadView | null>({ required: true });
const qc = useQueryClient();
/** Kept while the dialog closes, so its title does not empty. */
const shown = shallowRef(target.value);
watch(target, (t) => t && (shown.value = t));
const open = computed({ get: () => target.value !== null, set: (on: boolean) => on || (target.value = null) });
let busy = false;
async function accept() {
  if (busy || !shown.value) return;
  busy = true;
  await acceptThread(qc, shown.value).finally(() => (busy = false));
}
</script>

<template>
  <ConfirmAction
    v-if="shown"
    v-model:open="open"
    variant="primary"
    :title="$t('验收通过 #{no} {title}？', { no: shown.no, title: shown.title })"
    :description="$t('将会合并关联的 PR 并结束验收，合并后无法撤销。')"
    :confirm-label="$t('验收通过并合并')"
    @confirm="accept"
  />
</template>
