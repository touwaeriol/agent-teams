<script setup lang="ts">
/**
 * The row above a chat's message box (ComposerTop: the outline button on phones) with the
 * pending-cards tray in it while cards wait for the user; without them the slot stays empty, so
 * the row takes no height from md up.
 */
import { computed } from "vue";
import { useQuestions } from "@/api/queries";
import { pendingCards } from "@/lib/pending";
import ComposerTop from "../outline/ComposerTop.vue";
import type { WakeupScope } from "../schedules/wakeups";
import PendingTray from "./PendingTray.vue";

const props = defineProps<{ pid: string; cid: string | undefined; lead?: string; speaker?: string; wakeups?: WakeupScope }>();
const questions = useQuestions(() => props.cid);
const waiting = computed(() => pendingCards(questions.data.value).length > 0);
</script>

<template>
  <ComposerTop :cid="cid" :wakeups="wakeups" data-pending-dock>
    <template v-if="waiting && cid" #default><PendingTray :key="cid" :pid="pid" :cid="cid" :lead="lead" :speaker="speaker" /></template>
  </ComposerTop>
</template>
