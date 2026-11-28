<script setup lang="ts">
// What a role brings from my library (技能与 MCP): one row of chips per kind, each with its
// picture; ticked names no longer in the library show as deleted. `v-model` is the names.
import { $t } from "@/i18n";
import { Check } from "lucide-vue-next";
import { computed } from "vue";
import ItemIcon from "@/pages/settings/capabilities/ItemIcon.vue";
import { toggleSkill } from "@/lib/roles";
import ToggleChip from "./ToggleChip.vue";

export interface Choice {
  name: string;
  description: string;
  icon: string;
  builtin?: boolean;
  note?: string;
}
const props = defineProps<{ label: string; choices: Choice[]; empty: string }>();
const value = defineModel<string[]>({ required: true });
const missing = computed(() => value.value.filter((name) => !props.choices.some((c) => c.name === name)));
const toggle = (name: string) => (value.value = toggleSkill(value.value, name));
</script>

<template>
  <div class="flex flex-wrap items-center gap-1.5 border-t border-[#F1EFEA] pt-2.5 text-[13px]">
    <span class="mr-1 text-xs text-muted-foreground">{{ label }}</span>
    <span v-for="c in choices" :key="c.name" :title="c.description">
      <ToggleChip :on="value.includes(c.name)" class="inline-flex items-center gap-1" @click="toggle(c.name)">
        <Check v-if="value.includes(c.name)" class="size-3" />
        <ItemIcon :name="c.name" :icon="c.icon" :builtin="c.builtin" :size="16" />
        {{ c.name }}<span v-if="c.note" class="text-muted-foreground"> · {{ c.note }}</span>
      </ToggleChip>
    </span>
    <ToggleChip v-for="name in missing" :key="name" on @click="toggle(name)">{{ $t("{name}（已删除）", { name }) }}</ToggleChip>
    <span v-if="choices.length === 0" class="text-xs text-muted-foreground">{{ empty }}</span>
  </div>
</template>
