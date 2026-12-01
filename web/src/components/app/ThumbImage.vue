<script setup lang="ts">
/**
 * The picture inside an image thumbnail (composer strip, sent messages). When it does not load
 * (revoked preview, deleted or unreachable attachment) it shows the image icon and the file name
 * instead of an empty box; `error` lets the owner react too (e.g. ask whether it expired).
 */
import { ref, watch } from "vue";
import FileIcon from "./FileIcon.vue";

const props = defineProps<{ src: string; name: string; lazy?: boolean; imgClass?: string }>();
const emit = defineEmits<{ error: [] }>();
const broken = ref(false);
watch(() => props.src, () => (broken.value = false));
function failed() {
  broken.value = true;
  emit("error");
}
</script>

<template>
  <span v-if="broken" class="flex size-full flex-col items-center justify-center gap-0.5 px-1" data-thumb-broken>
    <FileIcon kind="image" :name="name" class="size-5 shrink-0" />
    <span class="w-full truncate text-center text-[10px] text-muted-foreground">{{ name }}</span>
  </span>
  <img v-else :src="src" :alt="name" :loading="lazy ? 'lazy' : undefined" :class="['size-full object-cover', imgClass]" @error="failed" />
</template>
