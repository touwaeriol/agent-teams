<script setup lang="ts">
// One row of 技能与 MCP: picture, name (built-ins carry a check, MCP servers 只读 / 可写), the source
// line and the description; clicking opens it, the ··· menu holds the rest.
import { $t } from "@/i18n";
import { BadgeCheck, MoreHorizontal } from "lucide-vue-next";
import { computed } from "vue";
import IconMenu from "@/components/common/IconMenu.vue";
import type { Item } from "./caps";
import ItemIcon from "./ItemIcon.vue";

export type RowCommand = "open" | "icon" | "remove";
const props = defineProps<{ item: Item }>();
const emit = defineEmits<{ command: [c: RowCommand] }>();
const commands = computed<{ c: RowCommand; label: string; danger?: boolean }[]>(() => {
  const open = { c: "open" as const, label: props.item.kind === "mcp" ? $t("编辑") : $t("查看") };
  if (props.item.builtin) return [open];
  return [open, { c: "icon", label: $t("换图标") }, { c: "remove", label: $t("删除"), danger: true }];
});
</script>

<template>
  <div class="group -mx-2.5 flex items-center gap-3.5 rounded-xl px-2.5 py-3 hover:bg-raised">
    <button type="button" class="flex min-w-0 flex-1 items-center gap-3.5 text-left" @click="emit('command', 'open')">
      <ItemIcon :name="item.name" :icon="item.icon" :builtin="item.builtin" />
      <span class="flex min-w-0 flex-col gap-0.5">
        <span class="flex items-center gap-1.5 text-sm font-medium">
          {{ item.name }}
          <BadgeCheck v-if="item.builtin" class="size-3.5 text-muted-foreground" :aria-label="$t('内置')" />
          <span
            v-if="item.kind === 'mcp'"
            :class="['rounded-full px-1.5 text-[11px] font-medium leading-[18px]', item.readOnly ? 'bg-sky-500/10 text-sky-700 dark:text-sky-300' : 'bg-orange-500/10 text-orange-700 dark:text-orange-300']"
            >{{ item.readOnly ? $t("只读") : $t("可写") }}</span
          >
        </span>
        <span class="text-xs text-muted-foreground">{{ item.meta }}</span>
        <span v-if="item.description" class="truncate text-[13px] text-[#4A4843] dark:text-foreground/80">{{ item.description }}</span>
      </span>
    </button>
    <IconMenu :label="$t('更多操作')" @command="(c: string) => emit('command', c as RowCommand)">
      <MoreHorizontal />
      <template #menu>
        <el-dropdown-item v-for="m in commands" :key="m.c" :command="m.c" :class="m.danger ? '!text-destructive' : ''">{{ m.label }}</el-dropdown-item>
      </template>
    </IconMenu>
  </div>
</template>
