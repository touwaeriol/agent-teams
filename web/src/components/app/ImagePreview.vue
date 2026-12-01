<script setup lang="ts">
/**
 * In-page image preview: a full-screen overlay over the current page (never a new tab). Wraps
 * Element Plus's ElImageViewer: Esc or a click on the mask closes; ←/→ and the arrow buttons switch
 * between images; the toolbar buttons, ↑/↓ and the mouse wheel zoom; "2 / 5" shows the position;
 * the button next to × copies the image shown.
 * Shown while `index` is a number (the image to start at); emits `close` to reset it to null.
 */
import { computed, ref, watch } from "vue";
import { Copy } from "lucide-vue-next";
import CopyImageButton from "./CopyImageButton.vue";

const props = defineProps<{ urls: string[]; index: number | null }>();
const emit = defineEmits<{ close: [] }>();
const start = computed(() => Math.min(Math.max(props.index ?? 0, 0), props.urls.length - 1));
const current = ref(0);
// Each opening starts at `index` (it passes through null between two).
watch(() => props.index, () => (current.value = start.value), { immediate: true });
</script>

<template>
  <el-image-viewer
    v-if="index !== null && urls.length > 0"
    :url-list="urls"
    :initial-index="start"
    teleported
    hide-on-click-modal
    show-progress
    :infinite="false"
    @switch="(i: number) => (current = i)"
    @close="emit('close')"
  >
    <CopyImageButton v-if="urls[current]" :src="urls[current]!" class="el-image-viewer__btn el-image-viewer__close at-viewer-copy">
      <Copy class="size-5" :stroke-width="2" />
    </CopyImageButton>
  </el-image-viewer>
</template>

