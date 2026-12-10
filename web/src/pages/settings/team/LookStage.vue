<script setup lang="ts">
// The look area's preview (#157): the role's office figure large (Avatar, office/looks.ts) with its name tag; a role
// with members (not the coordinator) shows two of them side by side, -1 and -2, whose hair tells them apart.
import { computed } from "vue";
import type { RoleView } from "@/api/views";
import Avatar from "@/components/app/avatar/Avatar.vue";
import type { OfficeLayout } from "@/office";
import { previewTags } from "@/lib/roles";

const props = defineProps<{ role: RoleView; layout: OfficeLayout; scale: number }>();
const tags = computed(() => previewTags(props.role));
const pair = computed(() => props.role.tier !== "coordinator");
</script>

<template>
  <div class="flex shrink-0 items-end justify-center gap-2.5 rounded-xl bg-[#F7F2EA] px-1.5 pb-2 pt-2.5 shadow-[inset_0_-14px_0_#EFE7DA] dark:bg-raised dark:shadow-none" data-look-stage>
    <Avatar :layout="layout" :look="role.look" :role="role.role" :tier="role.tier" :label="tags[0]" :scale="scale" />
    <Avatar v-if="pair" :layout="layout" :look="role.look" :role="role.role" :tier="role.tier" :label="tags[1]" :scale="Math.max(2, scale - 2)" />
  </div>
</template>
