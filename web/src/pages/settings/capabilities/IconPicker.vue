<script setup lang="ts">
// "换图标": picks an image file and emits it as a data URL ("" = back to the default picture).
import { $t } from "@/i18n";
import { ref } from "vue";
import { toast } from "@/lib/toast";
import { iconProblem } from "./caps";

defineProps<{ hasIcon: boolean }>();
const emit = defineEmits<{ pick: [icon: string] }>();
const input = ref<HTMLInputElement | null>(null);

function picked(e: Event) {
  const el = e.target as HTMLInputElement;
  const f = el.files?.[0];
  el.value = "";
  if (!f) return;
  const problem = iconProblem(f);
  if (problem) return void toast.error(problem);
  const reader = new FileReader();
  reader.onload = () => emit("pick", String(reader.result));
  reader.readAsDataURL(f);
}
defineExpose({ open: () => input.value?.click() });
</script>

<template>
  <span class="inline-flex gap-1.5">
    <input ref="input" type="file" accept="image/png,image/jpeg,image/webp,image/svg+xml" hidden @change="picked" />
    <el-button size="small" @click="input?.click()">{{ $t("换图标") }}</el-button>
    <el-button v-if="hasIcon" size="small" text @click="emit('pick', '')">{{ $t("用默认") }}</el-button>
  </span>
</template>
