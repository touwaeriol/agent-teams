<script setup lang="ts">
// A role's look (the office figure, no name tag) in a small tile: the list rows and the detail header (#157).
import { computed } from "vue";
import type { RoleView } from "@/api/views";
import Avatar from "@/components/app/avatar/Avatar.vue";
import type { OfficeLayout } from "@/office";
import { previewTags } from "@/lib/roles";

const props = defineProps<{ role: Pick<RoleView, "role" | "tier" | "look">; layout: OfficeLayout; size: number }>();
// The figure is 14 px tall at scale 1: fill most of the tile.
const scale = computed(() => Math.max(1, Math.floor((props.size - 6) / 14)));
</script>

<template>
  <span class="flex shrink-0 items-end justify-center overflow-hidden rounded-[10px] bg-[#F7F2EA] dark:bg-raised" :style="{ width: `${size}px`, height: `${size}px` }" data-role-avatar>
    <Avatar bare :layout="layout" :look="role.look" :role="role.role" :tier="role.tier" :label="previewTags(role)[0]" :scale="scale" />
  </span>
</template>
