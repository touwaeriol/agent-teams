<script setup lang="ts">
/** The card for a waiting question: a request for help in an employee's browser, a credential confirmation, a plan approval, a permission request, or a question (AskCard). */
import { defineAsyncComponent } from "vue";
import type { QuestionView } from "@/api/views";
import AskCard from "../chatcards/AskCard.vue";
import ServerGitItem from "../thread/ServerGitItem.vue";
import ApprovalCard from "./ApprovalCard.vue";
import PlanApprovalCard from "./PlanApprovalCard.vue";
import { askerName, type CardVariant } from "./variant";

const BrowserAskCard = defineAsyncComponent(() => import("@/components/browser/BrowserAskCard.vue"));
withDefaults(defineProps<{ cid: string; pid: string; question: QuestionView; variant?: CardVariant; leadName?: string }>(), { variant: "soft", leadName: undefined });
</script>

<template>
  <BrowserAskCard v-if="question.detail.browser" :cid="cid" :pid="pid" :question="question" :help="question.detail.browser" :variant="variant" />
  <ServerGitItem v-else-if="question.detail.server_git" :cid="cid" :pid="pid" :q="question" :variant="variant" />
  <PlanApprovalCard v-else-if="question.kind === 'approval' && question.detail.tool_name === 'ExitPlanMode'" :cid="cid" :pid="pid" :question="question" :variant="variant" />
  <ApprovalCard v-else-if="question.kind === 'approval'" :cid="cid" :pid="pid" :question="question" :variant="variant" />
  <AskCard v-else :cid="cid" :pid="pid" :question="question" :who="askerName(question, leadName)" />
</template>
