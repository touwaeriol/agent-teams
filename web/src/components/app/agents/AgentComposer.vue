<script setup lang="ts">
// The run's message box: grows with its text, Enter sends, Shift+Enter breaks, IME composition is
// respected; clears once the message went out.
import { $t } from "@/i18n";
import { onMounted, ref } from "vue";
import { threads as threadActions } from "@/api/actions";
import { useAction } from "@/api/mutations";
import { keys } from "@/api/queries";
import { useAutoGrow } from "@/components/app/composer/useAutoGrow";

const props = defineProps<{ tid: string; handle: string; pid?: string; reopens?: boolean; focus?: boolean }>();

const text = ref("");
const box = ref<HTMLTextAreaElement | null>(null);
useAutoGrow(box, text, { minRows: 1, maxHeight: () => 180 });
onMounted(() => props.focus && setTimeout(() => box.value?.focus(), 60));

const send = useAction((content: string) => threadActions.messageAgent(props.tid, props.handle, content), {
  invalidate: () => [
    keys.agents(props.tid),
    keys.agent(props.tid, props.handle),
    ...(props.pid ? [keys.office(props.pid), keys.projectAllAgents(props.pid)] : []),
  ],
  success: () => $t("已发给 {name}", { name: props.handle }),
  onSuccess: () => (text.value = ""),
});
const submit = () => text.value.trim() && !send.isPending.value && send.mutate(text.value.trim());

function onKey(e: KeyboardEvent) {
  if (e.key !== "Enter" || e.shiftKey || e.isComposing || e.keyCode === 229) return;
  e.preventDefault();
  submit();
}
</script>

<template>
  <form class="flex shrink-0 items-end gap-2 border-t bg-panel px-4 pb-[max(0.75rem,env(safe-area-inset-bottom))] pt-3" data-agent-composer @submit.prevent="submit">
    <textarea
      ref="box"
      v-model="text"
      rows="1"
      maxlength="50000"
      :aria-label="$t('发给 {name}', { name: handle })"
      :placeholder="reopens ? $t('发给 {name}（组长会收到抄送；发送后自动重开返工）', { name: handle }) : $t('发给 {name}（组长会收到抄送）', { name: handle })"
      class="min-h-[38px] flex-1 resize-none rounded-xl border border-input bg-background px-3 py-2 text-[13px] leading-5 outline-none focus:border-foreground/50"
      @keydown="onKey"
    />
    <el-button type="primary" native-type="submit" :disabled="!text.trim()" :loading="send.isPending.value">{{ $t("发送") }}</el-button>
  </form>
</template>
