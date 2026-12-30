<script setup lang="ts">
// What an employee asks the user to do in the tab on screen, in its own words, with 完成了 and 跳过.
import { computed } from "vue";
import { $t } from "@/i18n";
import { helpLine, tabUser, type Located } from "@/lib/browser/browsers";
import type { HelpRequest } from "@/lib/browser/requests";
import { speakerLabel } from "@/lib/people";
import { cn } from "@/lib/utils";
import { useAnswerHelp } from "./useBrowserActions";
import { useHelpNote } from "./useHelpNote";

const props = defineProps<{ request: HelpRequest; at?: Located; phone?: boolean }>();
const emit = defineEmits<{ done: [] }>();
const line = computed(() => helpLine(props.request, props.at));
const note = useHelpNote(() => props.request);
const answer = useAnswerHelp(() => props.request);
const who = computed(() => (props.at ? tabUser(props.at.browser, props.at.tab) : speakerLabel(props.request.asker)));
const reply = (skipped: boolean) => answer.mutate({ id: props.request.id, skipped, who: who.value }, { onSuccess: () => emit("done") });
const BUTTON = "inline-flex h-8 shrink-0 items-center justify-center whitespace-nowrap rounded-lg text-[13px] disabled:opacity-60";
</script>

<template>
  <div class="flex min-w-0 flex-1 items-center gap-1" data-help-row>
    <span class="flex min-w-0 flex-1 flex-col" role="status" data-help>
      <span :class="['text-[13px] font-medium leading-[18px]', phone ? 'line-clamp-4' : 'line-clamp-2']" :title="line">{{ line }}</span>
      <span v-if="note" class="truncate text-xs leading-4 text-muted-foreground" data-help-note>{{ note }}</span>
    </span>
    <button type="button" :class="cn(BUTTON, 'px-2 text-muted-foreground hover:bg-raised hover:text-foreground', phone && 'h-9 px-3')" :disabled="answer.isPending.value" data-browser-skip @click="reply(true)">{{ $t("跳过") }}</button>
    <button type="button" :class="cn(BUTTON, 'bg-primary px-3 font-medium text-primary-foreground hover:opacity-90', phone && 'h-9 px-4')" :disabled="answer.isPending.value" data-browser-done @click="reply(false)">{{ $t("完成了") }}</button>
  </div>
</template>
