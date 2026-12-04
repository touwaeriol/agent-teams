<script setup lang="ts">
import { $t } from "@/i18n";
/**
 * A session's title in its page header. Double-click (desktop) or the ⋯ menu's 重命名
 * (`editing`) renames it in place. A title taken from a reply's # heading fades in over a light
 * orange flash. A typed title carries a small pencil.
 */
import { Pencil } from "lucide-vue-next";
import { ref, watch } from "vue";
import type { ProjectView } from "@/api/views";
import InlineTitle from "@/components/common/InlineTitle.vue";
import { useSingleColumn } from "@/components/shell/nav";
import { cn } from "@/lib/utils";
import { useRenameProject } from "../rename";

const props = defineProps<{ project: ProjectView }>();
const editing = defineModel<boolean>("editing", { default: false });
const phone = useSingleColumn();
const rename = useRenameProject(() => props.project);
/** Set when this session's title is taken from a reply (not by a rename, not on switching sessions): it fades in over a flash. */
const arrived = ref(false);
watch(
  () => [props.project.id, props.project.name, props.project.title_source] as const,
  ([id, name, source], [wasId, before, was]) => (arrived.value = id === wasId && name !== before && source === "generated" && was !== "generated"),
);
</script>

<template>
  <InlineTitle v-if="editing" :value="project.name" :label="$t('重命名会话')" class="h-8 text-[15px] font-semibold" @save="rename.mutate" @done="editing = false" />
  <template v-else>
    <h1
      :key="project.name"
      :class="cn('min-w-0 truncate px-0.5 text-[15px] font-semibold', arrived && 'at-title-in')"
      :title="phone ? project.name : $t('{name}（双击重命名）', { name: project.name })"
      data-session-title
      @dblclick="!phone && (editing = true)"
    >
      {{ project.name }}
    </h1>
    <el-tooltip v-if="project.title_source === 'manual'" :content="$t('手工命名：不会被回复里的标题覆盖')" placement="bottom" :show-arrow="false">
      <span class="flex shrink-0 text-muted-foreground" tabindex="0" :aria-label="$t('手工命名：不会被回复里的标题覆盖')" data-title-manual>
        <Pencil class="size-3.5" :stroke-width="1.8" />
      </span>
    </el-tooltip>
  </template>
</template>
