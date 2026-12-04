<script setup lang="ts">
/** Frame of every admin console page: on phones the NavBar (back, the title; a pushed page of 我的), else the title, an optional line under it, optional buttons on the right (#actions), then the content. */
import NavBar from "@/components/shell/NavBar.vue";

defineProps<{ title: string; description?: string }>();
</script>

<template>
  <NavBar :title="title" />
  <main class="at-settings px-4 pb-14 pt-4 sm:px-8 sm:pt-8">
    <div class="flex w-full flex-col gap-5">
      <div class="flex items-start gap-1">
        <div class="flex min-w-0 flex-1 flex-col gap-1.5">
          <h1 class="text-2xl font-semibold single:hidden">{{ title }}</h1>
          <p v-if="description" class="text-[13px] text-muted-foreground">{{ description }}</p>
        </div>
        <div v-if="$slots.actions" class="flex shrink-0 items-center gap-2"><slot name="actions" /></div>
      </div>
      <slot />
    </div>
  </main>
</template>
