<script setup lang="ts">
// The message box at the bottom of the home: it writes to the coordinator and goes on to its chat, sharing that chat's draft.
import { $t } from "@/i18n";
import { computed } from "vue";
import { useRouter } from "vue-router";
import { useSendMessage } from "@/api/pending";
import { useCoordinator, useMe } from "@/api/queries";
import { useAttachments, type PendingImage } from "@/components/app/attachments";
import Composer from "@/components/app/Composer.vue";
import type { MessageRef } from "@/components/app/composer/assist";
import { useSingleColumn } from "@/components/shell/nav";
import { draftKey } from "@/lib/persist";

const props = defineProps<{ pid: string }>();
const router = useRouter();
const single = useSingleColumn();
const coordinator = useCoordinator(() => props.pid);
const me = useMe();
const cid = computed(() => coordinator.data.value?.conversation_id ?? "");
const draft = computed(() => draftKey(me.data.value?.id ?? (me.isError.value ? "anon" : undefined), props.pid, cid.value));
const attachments = useAttachments(() => props.pid, undefined, draft);
const send = useSendMessage(() => cid.value, { draft: () => draft.value, attachments, assist: () => ({ scope: "coordinator", pid: props.pid, cid: cid.value }) });

/** The message shows in the chat at once; a failure is told there, and puts the text back into the draft both boxes share. */
function onSend(text: string, images: string[], refs: MessageRef[], taken: PendingImage[]) {
  const sent = send(text, images, refs, taken);
  void router.push(`/projects/${props.pid}`);
  return sent;
}
</script>

<template>
  <div class="shrink-0 border-t border-border/60 bg-background px-3 py-2.5 page-sm:px-6 page-sm:pb-3.5" data-overview-composer>
    <Composer
      id="home-composer"
      class="mx-auto max-w-[1120px]"
      :variant="single ? 'inline' : 'large'"
      :label="$t('给统筹发消息')"
      :placeholder="$t('跟统筹说需求，或问进度（发送后进入统筹对话）')"
      :hint="$t('统筹只分派、不改代码')"
      :busy="!cid"
      :attachments="attachments"
      :on-send="onSend"
      :assist="cid ? { pid, cid, scope: 'coordinator' } : undefined"
      :draft-key="draft"
    />
  </div>
</template>
