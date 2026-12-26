<script setup lang="ts">
/** Task title on its own line below the top bar so header buttons never squeeze it; double-click or menu renames in place. */
import { Pin } from "lucide-vue-next";
import type { ThreadView } from "@/api/views";
import { useRenameThread } from "@/components/app/rename";
import InlineTitle from "@/components/common/InlineTitle.vue";
import { $t } from "@/i18n";

const props = defineProps<{ thread: ThreadView; small?: boolean }>();
const renaming = defineModel<boolean>("renaming", { default: false });
const rename = useRenameThread(() => props.thread);
</script>

<template>
  <InlineTitle v-if="renaming" :value="thread.title" :label="$t('重命名 #{no}', { no: thread.no })" :class="small ? undefined : 'h-9 text-[17px]'" @save="rename.mutate" @done="renaming = false" />
  <component :is="small ? 'p' : 'h1'" v-else :class="['at-wrap min-w-0', small ? 'truncate text-sm font-semibold' : 'text-xl font-semibold leading-7']" :title="small ? thread.title : undefined" @dblclick="renaming = true">
    <Pin v-if="thread.pinned_at" class="mr-1 inline size-3.5 rotate-45 align-[-1px] text-muted-foreground" :stroke-width="2" :aria-label="$t('已置顶')" />{{ thread.title }}
  </component>
</template>
