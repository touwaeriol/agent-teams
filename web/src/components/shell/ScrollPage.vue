<script setup lang="ts">
// Phone-locked scrollable page: keeps NavBar outside [data-page-scroller] so negative rubber-band pull-down
// never detaches the top bar from the status bar, while the body keeps native momentum and bounce.
import { computed, ref } from "vue";
import { largeTitleAt, useScrollTop } from "@/lib/largeTitle";
import { usePlatform } from "@/lib/platform";
import { cn } from "@/lib/utils";
import NavBar from "./NavBar.vue";

const props = defineProps<{
  title?: string;
  large?: boolean;
  barClass?: string;
  scrollerClass?: string;
  class?: string;
}>();

const android = usePlatform().platform === "android";
const scroller = ref<HTMLElement | null>(null);
const top = useScrollTop(scroller, () => props.large === true, () => scroller.value);
const state = computed(() => largeTitleAt(top.value));
</script>

<template>
  <div :class="cn('flex h-full min-h-0 min-w-0 flex-1 flex-col overflow-hidden', props.class)">
    <NavBar :title="title" :large="large" :scroller="scroller" body-large-title :class="barClass">
      <template v-if="$slots.left" #left><slot name="left" /></template>
      <template v-if="$slots.bar" #default><slot name="bar" /></template>
      <template v-if="$slots.right" #right><slot name="right" /></template>
    </NavBar>
    <div
      ref="scroller"
      data-page-scroller
      :class="cn('flex min-h-0 flex-1 flex-col overflow-y-auto overflow-x-hidden overscroll-y-contain', scrollerClass)"
    >
      <h1
        v-if="large && title"
        :class="cn('hidden shrink-0 origin-left truncate px-4 pb-2 font-bold single:block', android ? 'text-[28px] leading-9' : 'text-[34px] leading-[41px]')"
        :style="state.scale !== 1 ? { transform: `scale(${state.scale})` } : undefined"
        data-large-title
      >
        {{ title }}
      </h1>
      <slot />
    </div>
  </div>
</template>
