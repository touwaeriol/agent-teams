<script setup lang="ts">
import { RouterLink } from "vue-router";
import { cn } from "@/lib/utils";

const props = defineProps<{ to?: string; strong?: boolean; active?: boolean }>();
const emit = defineEmits<{ navigate: []; click: [e: MouseEvent] }>();
const rowClass = (on: boolean) =>
  cn("flex h-9 w-full items-center gap-2.5 rounded-lg px-2.5 text-left [&_svg]:size-4", props.strong && "font-medium", on ? "bg-accent font-medium" : "hover:bg-accent/60");
</script>

<template>
  <RouterLink v-if="to" v-slot="{ href, navigate, isExactActive }" :to="to" custom>
    <a
      :href="href"
      :class="rowClass(Boolean(active || isExactActive))"
      @click="
        (e) => {
          navigate(e);
          emit('click', e);
          emit('navigate');
        }
      "
    >
      <slot name="icon" />
      <slot />
    </a>
  </RouterLink>
  <button
    v-else
    type="button"
    :aria-pressed="active !== undefined ? active : undefined"
    :class="rowClass(Boolean(active))"
    @click="(e) => emit('click', e)"
  >
    <slot name="icon" />
    <slot />
  </button>
</template>
