<script setup lang="ts">
import { $t } from "@/i18n";
/** A dialog that only shows information, closed with one button (a sheet on phones and tablets: AdaptiveSheet). */
import { DIALOG_CLASS } from "@/lib/sheet";
import { cn } from "@/lib/utils";
import AdaptiveSheet from "./AdaptiveSheet.vue";

defineProps<{ title: string; description?: string; class?: string }>();
const open = defineModel<boolean>("open", { required: true });
</script>

<template>
  <AdaptiveSheet v-model:open="open" :title="title" :description="description" :class="cn(DIALOG_CLASS, $props.class)">
    <slot />
    <template #footer>
      <el-button type="primary" @click="open = false">{{ $t("完成") }}</el-button>
    </template>
  </AdaptiveSheet>
</template>
