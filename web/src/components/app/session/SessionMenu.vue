<script setup lang="ts">
import { $t } from "@/i18n";
/** The ⋯ menu of a session page: 重命名 (in place, the only way on phones). */
import { MoreHorizontal, Pencil } from "lucide-vue-next";
import DropdownMenu from "@/components/common/DropdownMenu.vue";

const emit = defineEmits<{ rename: [] }>();
</script>

<template>
  <DropdownMenu placement="bottom-end" @command="(c: string) => c === 'rename' && emit('rename')">
    <button type="button" :aria-label="$t('会话菜单')" class="flex size-8 items-center justify-center rounded-lg text-muted-foreground hover:bg-accent hover:text-foreground" data-session-menu>
      <MoreHorizontal class="size-4" />
    </button>
    <template #menu>
      <el-dropdown-item command="rename"><Pencil /> {{ $t("重命名") }}</el-dropdown-item>
    </template>
  </DropdownMenu>
</template>
