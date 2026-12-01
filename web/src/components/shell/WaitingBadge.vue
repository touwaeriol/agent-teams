<script setup lang="ts">
import { $t } from "@/i18n";
/**
 * A project row's waiting count (open cards for the user + threads to accept). Clicking it goes
 * straight to the newest card, scrolled to and flashed (?card=), or to the thread to accept; the
 * row's own link still restores the board. Stays shown while the row is hovered, with the ⋯ menu
 * beside it; on phones the hit area spans the row's height.
 */
import { useQueryClient } from "@tanstack/vue-query";
import { useRouter } from "vue-router";
import { fetchWaiting, keys } from "@/api/queries";
import type { ProjectView } from "@/api/views";
import { waitingLanding } from "@/lib/inbox";

const props = defineProps<{ project: ProjectView }>();
const emit = defineEmits<{ navigate: [] }>();
const qc = useQueryClient();
const router = useRouter();

async function go() {
  const pid = props.project.id;
  const waiting = await qc.fetchQuery({ queryKey: keys.waiting(pid), queryFn: () => fetchWaiting(pid), staleTime: 5_000 }).catch(() => undefined);
  // The count may be older than the list just fetched (a lost signal): fetch it again too.
  void qc.invalidateQueries({ queryKey: keys.projects });
  emit("navigate");
  await router.push(waitingLanding(props.project, waiting));
}
</script>

<template>
  <button
    type="button"
    :aria-label="$t('{n} 个待你处理，去处理', { n: project.waiting })"
    :title="$t('去处理')"
    class="flex h-full shrink-0 items-center px-1.5 max-md:px-3"
    data-waiting-badge-button
    @click="go"
  >
    <span class="flex h-[18px] min-w-[18px] items-center justify-center rounded-full bg-[#C2570C] px-[5px] text-[11px] font-semibold text-white hover:ring-2 hover:ring-[#F6C9A3]">
      {{ project.waiting }}
    </span>
  </button>
</template>
