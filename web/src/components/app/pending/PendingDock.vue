<script setup lang="ts">
/**
 * The strip above a chat's message box: the pending-cards tray, and on phones the outline button
 * in the same row (desktop keeps it in the header). A coordinator puts its other-threads line in
 * the default slot. Empty when there is nothing to show.
 */
import OutlineButton from "../outline/OutlineButton.vue";
import PendingTray from "./PendingTray.vue";

defineProps<{ pid: string; cid: string | undefined; lead?: string; speaker?: string }>();
</script>

<template>
  <div v-if="cid" class="empty:hidden" data-pending-dock>
    <div class="mb-2 flex items-center justify-end gap-2 empty:hidden">
      <PendingTray :pid="pid" :cid="cid" :lead="lead" :speaker="speaker" />
      <OutlineButton :cid="cid" place="dock" />
    </div>
    <slot />
  </div>
</template>
