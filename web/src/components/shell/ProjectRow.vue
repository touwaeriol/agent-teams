<script setup lang="ts">
import { $t } from "@/i18n";
import { RouterLink } from "vue-router";
import { usePrefetchProject } from "@/api/prefetch";
import type { ProjectView } from "@/api/views";
import { CodeXml, Loader2 } from "lucide-vue-next";
import ProjectIcon from "@/components/app/ProjectIcon.vue";
import SessionMark from "@/components/app/session/SessionMark.vue";
import { isSession, sessionMark } from "@/components/app/session/session";
import { sessionTip, titlePending } from "@/lib/titles";
import { cn } from "@/lib/utils";
import { useBoardLink } from "./lastBoard";
import ProjectMenu from "./ProjectMenu.vue";

const props = defineProps<{ project: ProjectView; current: boolean }>();
const emit = defineEmits<{ navigate: [] }>();
const linkOf = useBoardLink();
// Sessions open their own page, not a board.
const prefetch = usePrefetchProject(() => (isSession(props.project) ? null : props.project.id));
</script>

<template>
  <div :class="cn('group relative flex h-9 items-center rounded-lg', current ? 'bg-accent font-semibold' : 'hover:bg-accent/60')" v-on="prefetch">
    <RouterLink
      :to="linkOf(project)"
      :aria-current="current ? 'page' : undefined"
      :title="isSession(project) ? sessionTip(project) : undefined"
      class="flex h-full min-w-0 flex-1 items-center gap-2.5 px-2.5"
      @click="emit('navigate')"
    >
      <span v-if="isSession(project)" :aria-label="$t('会话')" :title="$t('会话')" class="flex size-[22px] shrink-0 items-center justify-center rounded-md bg-raised text-muted-foreground">
        <CodeXml class="size-3.5" :stroke-width="2" />
      </span>
      <ProjectIcon v-else :project="project" :size="22" />
      <span class="min-w-0 flex-1 truncate">{{ project.name }}</span>
      <Loader2 v-if="titlePending(project)" class="size-3 shrink-0 animate-spin text-muted-foreground" :aria-label="$t('生成标题中')" data-title-pending />
      <SessionMark v-if="sessionMark(project)" :mark="sessionMark(project)!" class="group-hover:hidden" />
      <span v-if="project.waiting > 0" class="flex h-[18px] min-w-[18px] items-center justify-center rounded-full bg-[#C2570C] px-[5px] text-[11px] font-semibold text-white group-hover:hidden">
        {{ project.waiting }}
      </span>
    </RouterLink>
    <ProjectMenu :project="project" />
  </div>
</template>
