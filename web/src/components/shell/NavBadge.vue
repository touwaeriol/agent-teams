<script setup lang="ts">
// The red count on the 收件箱 tab and rail entry (same look as WaitingBadge); nothing when zero.
defineProps<{ count: number }>();
</script>

<template>
  <span
    v-if="count > 0"
    class="absolute -right-2 -top-1 flex h-[18px] min-w-[18px] items-center justify-center rounded-full bg-[#C2570C] px-[5px] text-[11px] font-semibold leading-none text-white ring-2 ring-panel"
    data-nav-badge
  >
    {{ count > 99 ? "99+" : count }}
  </span>
</template>
