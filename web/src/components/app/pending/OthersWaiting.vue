<script setup lang="ts">
import { $t } from "@/i18n";
/** The coordinator's line under its tray: cards waiting in the project's other threads, counted per thread (each a link to its newest card), and 去待处理 →. */
import { computed } from "vue";
import { RouterLink } from "vue-router";
import { useWaiting } from "@/api/queries";
import { cardLink, othersByThread } from "@/lib/pending";

const props = defineProps<{ pid: string; cid: string | undefined }>();
const waiting = useWaiting(() => props.pid);
const counts = computed(() => othersByThread(waiting.data.value?.questions, props.cid));
</script>

<template>
  <p v-if="counts.length" class="flex min-w-0 flex-wrap items-center gap-x-1.5 px-1 pb-1.5 text-xs text-muted-foreground" data-others-waiting>
    <span>{{ $t("其他讨论串待处理（不含本对话）：") }}</span>
    <template v-for="(c, i) in counts" :key="c.no">
      <span v-if="i">·</span>
      <RouterLink v-if="c.card" :to="cardLink(c.card, { id: pid })" class="tabular-nums text-[#B4530B] hover:underline" data-others-link>#{{ c.no }} ×{{ c.count }}</RouterLink>
      <span v-else class="tabular-nums text-[#B4530B]">#{{ c.no }} ×{{ c.count }}</span>
    </template>
    <span>·</span>
    <RouterLink to="/inbox" class="text-foreground hover:underline">{{ $t("去待处理 →") }}</RouterLink>
  </p>
</template>
