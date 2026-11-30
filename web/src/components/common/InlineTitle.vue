<script setup lang="ts">
/**
 * Renaming in place: Enter or leaving the field saves, Esc cancels; an unchanged or empty title
 * saves nothing. `save` gets the new title; `done` always follows (the field closes).
 */
import { nextTick, onMounted, ref } from "vue";
import { cn } from "@/lib/utils";

const props = defineProps<{ value: string; label: string; class?: string }>();
const emit = defineEmits<{ save: [title: string]; done: [] }>();
const title = ref(props.value);
const input = ref<HTMLInputElement | null>(null);
let finished = false;
function finish(keep: boolean) {
  if (finished) return;
  finished = true;
  const t = title.value.trim();
  if (keep && t && t !== props.value) emit("save", t);
  emit("done");
}
onMounted(() =>
  nextTick(() => {
    input.value?.focus();
    input.value?.select();
  }),
);
</script>

<template>
  <input
    ref="input"
    v-model="title"
    maxlength="200"
    :aria-label="label"
    :class="cn('h-7 min-w-0 flex-1 rounded-md border border-input bg-background px-1.5 text-sm font-medium outline-none focus:border-ring', props.class)"
    @keydown.enter.prevent="!$event.isComposing && finish(true)"
    @keydown.esc.prevent.stop="finish(false)"
    @blur="finish(true)"
    @click.stop
  />
</template>
