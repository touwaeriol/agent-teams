<script setup lang="ts">
/** A modal form: title, fields, one submit button that shows progress. `v-model:open`. A dialog on the desktop, a sheet on phones and tablets (AdaptiveSheet), where the button sits in the sheet's footer. */
import { isTouchPlatform } from "@/lib/platform";
import { DIALOG_CLASS, useSheetForm } from "@/lib/sheet";
import { cn } from "@/lib/utils";
import { ref, useId } from "vue";
import AdaptiveSheet from "./AdaptiveSheet.vue";
import Spinner from "./Spinner.vue";

withDefaults(defineProps<{ title: string; description?: string; submitLabel: string; busy?: boolean; disabled?: boolean; class?: string; width?: string }>(), {
  description: undefined,
  class: undefined,
  width: "32rem",
});
const open = defineModel<boolean>("open", { required: true });
const emit = defineEmits<{ submit: [] }>();
const form = ref<HTMLFormElement | null>(null);
const formId = useId();
const dialog = useSheetForm();
/** Like Radix: the first field takes focus when the dialog opens (not on touch screens: that would pop the keyboard up). */
const focusFirst = () => isTouchPlatform() || form.value?.querySelector<HTMLElement>("input, textarea, select")?.focus();
</script>

<template>
  <AdaptiveSheet v-model:open="open" :title="title" :description="description" :class="cn(DIALOG_CLASS, $props.class)" :width="width" destroy-on-close @opened="focusFirst">
    <template v-if="$slots.description" #description><slot name="description" /></template>
    <form :id="formId" ref="form" class="flex flex-col gap-4" @submit.prevent="emit('submit')">
      <slot />
      <div v-if="dialog === 'dialog'" class="flex flex-col-reverse gap-2 sm:flex-row sm:justify-end">
        <el-button type="primary" native-type="submit" :disabled="disabled || busy">
          <Spinner v-if="busy" />
          {{ submitLabel }}
        </el-button>
      </div>
    </form>
    <template v-if="dialog !== 'dialog'" #footer>
      <el-button type="primary" native-type="submit" :form="formId" :disabled="disabled || busy">
        <Spinner v-if="busy" />
        {{ submitLabel }}
      </el-button>
    </template>
  </AdaptiveSheet>
</template>
