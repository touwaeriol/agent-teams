<script setup lang="ts">
/** 占位：首页 / 统筹 切换（正式的在 components/shell/ProjectTabs.vue）。 */
import { RouterLink } from "vue-router";

const props = defineProps<{ pid: string; current: "home" | "chat" }>();
const TABS = [
  { id: "home", label: "首页", to: `/projects/${props.pid}/overview` },
  { id: "chat", label: "统筹", to: `/projects/${props.pid}` },
] as const;
</script>

<template>
  <nav aria-label="项目页面" class="flex h-8 shrink-0 items-center rounded-full bg-raised p-[3px]">
    <RouterLink
      v-for="t in TABS"
      :key="t.id"
      :to="t.to"
      :aria-current="current === t.id ? 'page' : undefined"
      :class="['flex h-[26px] items-center whitespace-nowrap rounded-full px-3 text-[13px]', current === t.id ? 'bg-panel font-medium text-foreground shadow-sm' : 'text-muted-foreground hover:text-foreground']"
    >
      {{ t.label }}
    </RouterLink>
  </nav>
</template>
