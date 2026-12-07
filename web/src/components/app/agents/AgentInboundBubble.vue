<script setup lang="ts">
// A message to the run (the lead's instruction, a later message from the lead or the user): a
// right-hand bubble under its sender and time; a long one starts clamped with 展开全部.
import { $t } from "@/i18n";
import { ref } from "vue";
import { clock } from "@/lib/utils";
import type { AgentRunEntry } from "./agents";

const props = defineProps<{ entry: AgentRunEntry; long: boolean; threadNo?: number | null; instruction?: boolean }>();
const open = ref(false);
const sender = () => (props.entry.role === "user" ? $t("你") : props.threadNo ? $t("组长 #{no}", { no: props.threadNo }) : $t("组长"));
</script>

<template>
  <div class="flex max-w-[88%] flex-col items-end gap-1 self-end" data-inbound :data-role="entry.role">
    <span class="text-xs text-muted-foreground">{{ sender() }}<template v-if="entry.created_at"> · {{ clock(entry.created_at) }}</template></span>
    <div class="flex min-w-0 flex-col gap-1.5 rounded-2xl bg-raised px-3.5 py-2.5 text-[13px] leading-relaxed">
      <p :class="['at-wrap m-0 whitespace-pre-wrap', long && !open && 'line-clamp-4']" data-inbound-text>{{ entry.content }}</p>
      <slot />
      <button v-if="long" type="button" class="self-start text-xs font-medium text-brand hover:underline" data-inbound-toggle @click="open = !open">
        {{ open ? (instruction ? $t("收起指令 ▴") : $t("收起 ▴")) : instruction ? $t("展开全部指令 ▾") : $t("展开全部 ▾") }}
      </button>
    </div>
  </div>
</template>
