<script setup lang="ts">
/** Requests to send a non-GitHub repository's own credential to a server, confirmed above the thread's message box. */
import { computed } from "vue";
import { useQuestions } from "@/api/queries";
import type { QuestionView } from "@/api/views";
import { serverGitConfirms } from "@/lib/ask";
import ServerGitItem from "./ServerGitItem.vue";

const props = defineProps<{ pid: string; cid: string }>();
const questions = useQuestions(() => props.cid);
const open = computed<QuestionView[]>(() => serverGitConfirms(questions.data.value));
</script>

<template>
  <div v-if="open.length" class="mb-2 flex flex-col gap-2" data-testid="server-git-confirm">
    <ServerGitItem v-for="q in open" :key="q.id" :pid="pid" :cid="cid" :q="q" />
  </div>
</template>
