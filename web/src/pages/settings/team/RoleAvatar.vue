<script setup lang="ts">
// A role's look as a small avatar (#157): the office figure's head and shoulders (Avatar, office/looks.ts) on a tile
// tinted with the look's colour, for the list rows and the collapsed detail title.
import { computed } from "vue";
import type { RoleView } from "@/api/views";
import Avatar from "@/components/app/avatar/Avatar.vue";
import type { OfficeLayout } from "@/office";
import { previewTags } from "@/lib/roles";

const props = defineProps<{ role: Pick<RoleView, "role" | "tier" | "look">; layout: OfficeLayout; size: number }>();
const ROWS = 9;
const scale = computed(() => Math.max(1, Math.floor((props.size * 0.8) / ROWS)));
const tint = computed(() => `color-mix(in srgb, ${props.role.look.color ?? "#4A4843"} 16%, white)`);
</script>

<template>
  <span class="flex shrink-0 items-end justify-center overflow-hidden" :style="{ width: `${size}px`, height: `${size}px`, borderRadius: `${Math.round(size / 4)}px`, background: tint }" data-role-avatar>
    <Avatar bare :rows="ROWS" :layout="layout" :look="role.look" :role="role.role" :tier="role.tier" :label="previewTags(role)[0]" :scale="scale" />
  </span>
</template>
