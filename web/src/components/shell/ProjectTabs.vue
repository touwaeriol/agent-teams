<script setup lang="ts">
// Cross-block placeholder for A's ProjectTabs.vue: switches between 项目首页 and 统筹对话.
import { RouterLink } from "vue-router";
import { cn } from "@/lib/utils";

defineProps<{ pid: string; current: "home" | "chat" }>();

const TAB = "inline-flex h-[28px] items-center justify-center rounded-full px-3 text-[13px] transition-colors";
const ON = "bg-panel font-medium text-foreground shadow-[0_1px_2px_rgba(0,0,0,0.08)]";
const OFF = "text-muted-foreground hover:text-foreground";
</script>

<template>
  <nav aria-label="项目视图" class="inline-flex h-[34px] shrink-0 items-center rounded-full bg-raised p-[3px]" data-project-tabs>
    <RouterLink :to="`/projects/${pid}/overview`" :aria-current="current === 'home' ? 'page' : undefined" :class="cn(TAB, current === 'home' ? ON : OFF)">首页</RouterLink>
    <RouterLink :to="`/projects/${pid}`" :aria-current="current === 'chat' ? 'page' : undefined" :class="cn(TAB, current === 'chat' ? ON : OFF)">统筹</RouterLink>
  </nav>
</template>
