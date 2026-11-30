<script setup lang="ts">
import { $t } from "@/i18n";
/**
 * A session's title in its page header. Double-click (desktop) or the ⋯ menu's 重命名
 * (`editing`) renames it in place. While the title model writes it the title is grey with
 * 「⟳ 生成标题中」 (only the spinner on phones); the generated title fades in over a light
 * orange flash; a failure just drops the mark. A typed title carries a small pencil.
 */
import { Loader2, Pencil } from "lucide-vue-next";
import { computed, ref, watch } from "vue";
import type { ProjectView } from "@/api/views";
import InlineTitle from "@/components/common/InlineTitle.vue";
import { useIsMobile } from "@/lib/media";
import { titlePending } from "@/lib/titles";
import { cn } from "@/lib/utils";
import { useRenameProject } from "../rename";

const props = defineProps<{ project: ProjectView }>();
const editing = defineModel<boolean>("editing", { default: false });
const phone = useIsMobile();
const rename = useRenameProject(() => props.project);
const pending = computed(() => titlePending(props.project));
/** Set when a pending title is replaced by the model's (not by a rename): the title fades in over a flash. */
const arrived = ref(false);
watch(
  () => [props.project.name, pending.value] as const,
  ([name, now], [before, was]) => (arrived.value = was && !now && name !== before && props.project.title_source === "generated"),
);
</script>

<template>
  <InlineTitle v-if="editing" :value="project.name" :label="$t('重命名会话')" class="h-8 text-[15px] font-semibold" @save="rename.mutate" @done="editing = false" />
  <template v-else>
    <h1
      :key="project.name"
      :class="cn('min-w-0 truncate px-0.5 text-[15px] font-semibold', pending && 'text-muted-foreground', arrived && 'at-title-in')"
      :title="phone ? project.name : $t('{name}（双击重命名）', { name: project.name })"
      data-session-title
      @dblclick="!phone && (editing = true)"
    >
      {{ project.name }}
    </h1>
    <el-tooltip v-if="project.title_source === 'manual'" :content="$t('手工命名：后台生成的标题不会覆盖')" placement="bottom" :show-arrow="false">
      <span class="flex shrink-0 text-muted-foreground" tabindex="0" :aria-label="$t('手工命名：后台生成的标题不会覆盖')" data-title-manual>
        <Pencil class="size-3.5" :stroke-width="1.8" />
      </span>
    </el-tooltip>
    <span v-if="pending" class="flex shrink-0 items-center gap-1 text-xs text-muted-foreground" role="status" :aria-label="$t('生成标题中')" data-title-pending>
      <Loader2 class="size-3.5 animate-spin" :stroke-width="2" />
      <span v-if="!phone">{{ $t("生成标题中") }}</span>
    </span>
  </template>
</template>
