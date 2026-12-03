<script setup lang="ts">
import { $t } from "@/i18n";
/**
 * The thread page's phone header (#81 K4): ☰ · in the middle 「项目名 ›」 (back to the project's
 * chat) over the thread capsule, which opens the thread menu (任务 / 交付物 / 成员 / 标记为已解决 / 归档 / 暂停 /
 * 重命名 …; renaming edits the capsule in place) · the overview button, back to the thread list
 * (`back`: the page's toList, which does not grow the history). The node status the wide header
 * shows sits read-only at the top of the menu.
 */
import { ChevronRight } from "lucide-vue-next";
import { ref } from "vue";
import { RouterLink } from "vue-router";
import { useProject } from "@/api/queries";
import type { ThreadView } from "@/api/views";
import InlineTitle from "@/components/common/InlineTitle.vue";
import MobileTopBar from "@/components/shell/MobileTopBar.vue";
import OverviewButton from "@/components/shell/OverviewButton.vue";
import { useRenameThread } from "../rename";
import { threadNodes } from "@/lib/threadList";
import NodeStatus from "../NodeStatus.vue";
import ThreadMenu from "../ThreadMenu.vue";
import type { ThreadViewId } from "../threadMenu";
import type { ThreadNav } from "./detail";
import ThreadCapsule from "./ThreadCapsule.vue";

const props = defineProps<{ thread: ThreadView; fullHref?: string; nav?: ThreadNav }>();
const emit = defineEmits<{ back: []; view: [view: ThreadViewId] }>();
const project = useProject(() => props.thread.project_id);
const renaming = ref(false);
const rename = useRenameThread(() => props.thread);
const CAPSULE =
  "flex h-8 min-w-0 max-w-full items-center gap-2 rounded-full border border-[#E7E5E0] bg-panel pl-3 pr-3.5 shadow-[0_1px_2px_rgba(0,0,0,0.05)] dark:border-border";
</script>

<template>
  <MobileTopBar>
    <div class="flex min-w-0 max-w-full flex-col items-center gap-0.5">
      <RouterLink :to="`/projects/${thread.project_id}`" class="flex max-w-full items-center text-[11px] leading-4 text-muted-foreground" data-project-link>
        <span class="truncate">{{ project.data.value?.name ?? $t("项目") }}</span>
        <ChevronRight class="size-3 shrink-0" :stroke-width="2" />
      </RouterLink>
      <div v-if="renaming" :class="CAPSULE">
        <InlineTitle :value="thread.title" :label="$t('重命名 #{no}', { no: thread.no })" @save="rename.mutate" @done="renaming = false" />
      </div>
      <ThreadMenu
        v-else
        :thread="thread"
        :full-href="fullHref"
        :nav="nav"
        with-views
        shortcuts
        class="min-w-0 max-w-full"
        :button-class="CAPSULE"
        @view="(v) => emit('view', v)"
        @rename="renaming = true"
        @deleted="emit('back')"
      >
        <ThreadCapsule :thread="thread" />
        <template #info>
          <li role="none" class="flex items-center gap-2 px-4 py-1.5 text-[13px] text-muted-foreground" data-menu-node>
            <NodeStatus :thread="thread" :size="14" />
            <span class="min-w-0 truncate">{{ $t("节点：{label}", { label: threadNodes(thread).label }) }}</span>
          </li>
        </template>
      </ThreadMenu>
    </div>
    <template #right><OverviewButton :pid="thread.project_id" @click="emit('back')" /></template>
  </MobileTopBar>
</template>
