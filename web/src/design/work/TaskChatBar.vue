<script setup lang="ts">
/** 收起的“和组长直接说”：停在任务页底部，点一下展开成完整的聊天和输入框。 */
import { ChevronUp, MessageSquareText } from "lucide-vue-next";
import { computed } from "vue";
import type { ThreadView } from "@/api/views";
import { leadOf } from "@/lib/present";

const props = defineProps<{ thread: ThreadView; page?: boolean }>();
const emit = defineEmits<{ open: [] }>();
const archived = computed(() => props.thread.status === "archived");
const sub = computed(() => (archived.value ? "归档了，只能看以前的对话" : `发要求、给文件、引用任务，${leadOf(props.thread)?.name ?? "组长"} 会直接收到`));
</script>

<template>
  <div class="shrink-0 border-t bg-panel">
    <div :class="['at-reading px-4 py-3', page && 'page-sm:px-6 page-sm:pb-4']" style="--at-reading-width: 760px">
      <button
        type="button"
        class="flex min-h-12 w-full items-center gap-3 rounded-2xl border border-input bg-panel px-4 py-2 text-left shadow-[0_2px_12px_-4px_rgba(0,0,0,0.08)] hover:bg-raised/50"
        aria-expanded="false"
        data-open-chat
        @click="emit('open')"
      >
        <MessageSquareText class="size-[18px] shrink-0 text-info" :stroke-width="1.8" aria-hidden="true" />
        <span class="min-w-0 flex-1">
          <span class="block text-sm font-medium leading-5">{{ archived ? "看和组长的对话" : "和组长直接说" }}</span>
          <span class="block truncate text-xs leading-[18px] text-muted-foreground">{{ sub }}</span>
        </span>
        <ChevronUp class="size-4 shrink-0 text-muted-foreground" :stroke-width="1.8" aria-hidden="true" />
      </button>
    </div>
  </div>
</template>
