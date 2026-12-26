<script setup lang="ts">
import { $t } from "@/i18n";
import { Square } from "lucide-vue-next";
import { computed } from "vue";
import { conversations } from "@/api/actions";
import { useAction } from "@/api/mutations";
import { useSendMessage } from "@/api/pending";
import { useMe } from "@/api/queries";
import type { CoordinatorView } from "@/api/views";
import { useAttachments } from "@/components/app/attachments";
import Composer from "@/components/app/Composer.vue";
import { draftKey } from "@/lib/persist";
import { coordinatorBusy } from "./logic";
import { ownName, personName, personPrefix } from "@/lib/people";

const props = defineProps<{ pid: string; coordinator?: CoordinatorView }>();
const cid = computed(() => props.coordinator?.conversation_id ?? "");
const me = useMe();
// Drafts (text, attachments, @ references) are kept per viewer and conversation across remounts.
const draft = computed(() => draftKey(me.data.value?.id ?? (me.isError.value ? "anon" : undefined), props.pid, cid.value));
const attachments = useAttachments(() => props.pid, undefined, draft);
// The message shows in the chat at once (api/pending.ts); the box does not wait for the server.
const send = useSendMessage(() => cid.value, { draft: () => draft.value, attachments, assist: () => ({ scope: "coordinator", pid: props.pid, cid: cid.value }) });
const stop = useAction(() => conversations.interrupt(cid.value), { success: $t("已让统筹停下") });
const own = computed(() => ownName(props.coordinator?.employee.name));
const who = computed(() => personPrefix(personName(props.coordinator?.employee.name)));
const label = computed(() =>
  !own.value ? $t("给统筹发消息") : /^[A-Za-z0-9]/.test(own.value) ? $t("给 {who}发消息", { who: who.value }) : $t("给{who}发消息", { who: who.value }),
);
</script>

<template>
  <div class="shrink-0 bg-background px-3 pb-3 page-sm:px-6 page-sm:pb-5">
    <Composer
      id="boss"
      class="mx-auto max-w-[700px]"
      :label="label"
      :placeholder="$t('说需求或问进度，{who}会开任务去做；/ 命令，{at} 引用文件和任务', { who, at: '@' })"
      :hint="$t('{who}只分派、不改代码', { who })"
      :attachments="attachments"
      :on-send="send"
      :assist="{ pid, cid, scope: 'coordinator' }"
      :draft-key="draft"
    >
      <template #extra>
        <button
          v-if="coordinatorBusy(coordinator)"
          type="button"
          :aria-label="$t('停止')"
          class="tap-area flex size-8 items-center justify-center rounded-lg border border-input bg-panel"
          @click="stop.mutate()"
        >
          <Square class="size-3 fill-current" />
        </button>
      </template>
    </Composer>
  </div>
</template>
