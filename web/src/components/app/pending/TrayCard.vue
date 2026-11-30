<script setup lang="ts">
/** One card in the pending-cards tray, by kind: a question, a permission request, a plan's summary, or a credential confirmation. */
import { computed } from "vue";
import type { QuestionView } from "@/api/views";
import { trayKind } from "@/lib/pending";
import ApprovalCard from "../cards/ApprovalCard.vue";
import { askerName } from "../cards/variant";
import AskCard from "../chatcards/AskCard.vue";
import ServerGitItem from "../thread/ServerGitItem.vue";
import PlanSummary from "./PlanSummary.vue";

const props = defineProps<{ pid: string; cid: string; question: QuestionView; lead?: string }>();
const emit = defineEmits<{ locate: [] }>();
const kind = computed(() => trayKind(props.question));
</script>

<template>
  <PlanSummary v-if="kind === 'plan'" :question="question" @locate="emit('locate')" />
  <ApprovalCard v-else-if="kind === 'approval'" :cid="cid" :pid="pid" :question="question" variant="tray" />
  <ServerGitItem v-else-if="kind === 'server_git'" :cid="cid" :pid="pid" :q="question" />
  <AskCard v-else :cid="cid" :pid="pid" :question="question" :who="askerName(question, lead)" tray />
</template>
