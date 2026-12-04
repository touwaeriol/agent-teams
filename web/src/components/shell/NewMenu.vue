<script setup lang="ts">
// 新建 on phones and tablets (#107 design §2): a + that opens 新项目 / 新会话 — at the top of the navigation rail, at the
// top right of the project list in the one-column layout. The button's look comes from the caller.
import { Plus } from "lucide-vue-next";
import { useRouter } from "vue-router";
import DropdownMenu from "@/components/common/DropdownMenu.vue";
import { $t } from "@/i18n";

defineProps<{ buttonClass: string; placement?: "bottom-start" | "bottom-end" }>();
const router = useRouter();
const NEW: Record<string, string> = { project: "/projects/new", session: "/sessions/new" };
</script>

<template>
  <DropdownMenu :placement="placement" @command="(c: string) => router.push(NEW[c])">
    <button type="button" :aria-label="$t('新建')" :title="$t('新建')" :class="buttonClass" data-new-menu>
      <Plus class="size-6" :stroke-width="2" />
    </button>
    <template #menu>
      <el-dropdown-item command="project">{{ $t("新项目") }}</el-dropdown-item>
      <el-dropdown-item command="session">{{ $t("新建会话") }}</el-dropdown-item>
    </template>
  </DropdownMenu>
</template>
