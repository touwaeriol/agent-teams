<script setup lang="ts">
// The phone header of every page (#81 D1, three parts like the Claude app): ☰ on the left (the
// drawer), the page's own centre (default slot: a project, a thread, a session title) and its
// round buttons on the right. `left` holds extra buttons after ☰ (‹ back). Hidden from md up,
// where each page keeps its own header.
import NavButton from "./NavButton.vue";
</script>

<template>
  <header class="flex h-14 shrink-0 items-center gap-2 border-b border-[#EFEDE8] bg-panel px-2.5 md:hidden" data-mobile-topbar>
    <NavButton />
    <slot name="left" />
    <div class="flex min-w-0 flex-1 justify-center"><slot /></div>
    <div class="flex shrink-0 items-center gap-1.5"><slot name="right" /></div>
  </header>
</template>
