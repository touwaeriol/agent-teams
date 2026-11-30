<script setup lang="ts">
import { $t } from "@/i18n";
/** The ⋯ menu of a session page: 重命名 (in place, the only way on phones) and, with a title model set up, 用模型重新生成标题. */
import { MoreHorizontal, Pencil, Sparkles } from "lucide-vue-next";
import { useAction } from "@/api/mutations";
import { keys } from "@/api/queries";
import { titleModel, useTitleModelConfig } from "@/api/titleModel";
import type { ProjectView } from "@/api/views";
import DropdownMenu from "@/components/common/DropdownMenu.vue";
import { titlePending } from "@/lib/titles";

const props = defineProps<{ project: ProjectView }>();
const emit = defineEmits<{ rename: [] }>();
const config = useTitleModelConfig();
const regenerate = useAction(() => titleModel.regenerate(props.project.id), { invalidate: () => [keys.projects, keys.project(props.project.id)] });
const COMMANDS: Record<string, () => void> = { rename: () => emit("rename"), regenerate: () => regenerate.mutate() };
</script>

<template>
  <DropdownMenu placement="bottom-end" @command="(c: string) => COMMANDS[c]?.()">
    <button type="button" :aria-label="$t('会话菜单')" class="flex size-8 items-center justify-center rounded-lg text-muted-foreground hover:bg-accent hover:text-foreground" data-session-menu>
      <MoreHorizontal class="size-4" />
    </button>
    <template #menu>
      <el-dropdown-item command="rename"><Pencil /> {{ $t("重命名") }}</el-dropdown-item>
      <el-dropdown-item v-if="config.data.value?.enabled" command="regenerate" :disabled="titlePending(project) || regenerate.isPending.value">
        <Sparkles /> {{ $t("用模型重新生成标题") }}
      </el-dropdown-item>
    </template>
  </DropdownMenu>
</template>
