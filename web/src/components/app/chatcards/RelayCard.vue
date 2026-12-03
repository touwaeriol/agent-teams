<script setup lang="ts">
import { $t } from "@/i18n";
/**
 * A message between threads or with the coordinator (meta.relay), folded to one line like the
 * Claude app: "已向 #7 标题 发送 1 条消息" on the sender's side, "来自 #3 标题 的 1 条消息" on the
 * receiver's, a subthread's report "子讨论串 #7 标题 · 已完成", an opened subthread. Unfolding shows
 * the text; "查看讨论串" opens the other thread. Same line as a system event (FoldRow).
 */
import { GitBranchPlus, MessageSquareShare } from "lucide-vue-next";
import { computed, ref } from "vue";
import { RouterLink } from "vue-router";
import type { MessageView } from "@/api/views";
import Markdown from "@/components/Markdown.vue";
import { relayHasBody, relayHeader, relayThreadNo } from "@/lib/relay";
import { clock } from "@/lib/utils";
import FoldRow from "../FoldRow.vue";

const props = defineProps<{ message: MessageView; pid: string }>();
const relay = computed(() => props.message.meta.relay!);
const header = computed(() => relayHeader(relay.value));
const no = computed(() => relayThreadNo(relay.value));
const body = computed(() => relayHasBody(props.message));
const link = computed(() => (no.value != null ? `/projects/${props.pid}/threads/${no.value}` : null));
const open = ref(false);
</script>

<template>
  <section :aria-label="$t('讨论串之间的消息')" :data-relay="relay.dir">
    <FoldRow v-model:open="open" :icon="body ? MessageSquareShare : GitBranchPlus" :time="clock(message.created_at)" :foldable="body">
      <span class="min-w-0 truncate">{{ header }}</span>
      <template #below>
        <RouterLink v-if="link && !body" :to="link" class="ml-5 self-start text-xs text-primary hover:underline">{{ $t("查看讨论串") }}</RouterLink>
      </template>
      <template #body>
        <Markdown :source="message.content" class="text-sm leading-6" />
        <RouterLink v-if="link" :to="link" class="mt-1.5 inline-block text-xs text-primary hover:underline">{{ $t("查看讨论串") }}</RouterLink>
      </template>
    </FoldRow>
  </section>
</template>
