<script setup lang="ts">
// A run's output, read only (#119): slides in from the right on the desktop, a bottom sheet on
// phones (AgentOutputBody.vue is the inside).
import { computed } from "vue";
import BottomSheet from "@/components/common/BottomSheet.vue";
import { useSheetForm } from "@/lib/sheet";
import AgentOutputBody from "./AgentOutputBody.vue";

const props = defineProps<{ tid: string; handle: string | null; title?: string; focusMessage?: boolean }>();
const emit = defineEmits<{ close: [] }>();
const open = computed({ get: () => props.handle !== null, set: (o: boolean) => !o && emit("close") });
const form = useSheetForm();
const heading = computed(() => [props.handle, props.title].filter(Boolean).join(" · "));
</script>

<template>
  <el-drawer v-if="form === 'dialog'" v-model="open" :title="heading" size="min(560px, 92vw)" append-to-body class="at-agent-output">
    <AgentOutputBody v-if="handle" :key="handle" :tid="tid" :handle="handle" :focus-message="focusMessage" />
  </el-drawer>
  <BottomSheet v-else v-model:open="open" :title="heading" detent="large">
    <AgentOutputBody v-if="handle" :key="handle" :tid="tid" :handle="handle" :focus-message="focusMessage" />
  </BottomSheet>
</template>
