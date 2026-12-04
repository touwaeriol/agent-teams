<script setup lang="ts">
import { $t } from "@/i18n";
/**
 * At the end of a finished thread's chat: every deliverable the thread published, the lead's and
 * the members' alike (by thread, not by publisher), and its PRs, as one row of compact tags.
 */
import { computed } from "vue";
import { useThreadDeliverables } from "@/api/queries";
import type { ThreadView } from "@/api/views";
import { isLibraryDeliverable } from "@/lib/library";
import { showReviewCard, threadPRs } from "@/lib/present";
import DeliverableTags from "../DeliverableTags.vue";

const props = defineProps<{ pid: string; thread: ThreadView }>();
const list = useThreadDeliverables(() => props.pid, () => props.thread.no);
const items = computed(() => (list.data.value?.items ?? []).filter((d) => d.kind !== "pr" && isLibraryDeliverable(d)));
// While the ReviewCard below shows, it already lists the PRs.
const prs = computed(() => (showReviewCard(props.thread) ? [] : threadPRs(props.thread)));
</script>

<template>
  <section v-if="items.length || prs.length" :aria-label="$t('本讨论串的交付物')" data-thread-deliverables>
    <DeliverableTags :pid="pid" :items="items" :prs="prs" />
  </section>
</template>
