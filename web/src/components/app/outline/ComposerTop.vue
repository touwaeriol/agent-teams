<script setup lang="ts">
// The row right above a chat's message box, shared by the session, thread and coordinator chats:
// on phones the outline button (the header has no room), then whatever the host puts in the slot
// (the pending-cards tray), side by side; on phones also the timer pill when `wakeups` is given
// (from md up it sits in the header). Renders nothing while it has nothing to show.
import { useSlots } from "vue";
import { useIsMobile } from "@/lib/media";
import WakeupButton from "../schedules/WakeupButton.vue";
import type { WakeupScope } from "../schedules/wakeups";
import OutlineButton from "./OutlineButton.vue";

defineProps<{ cid: string | undefined; wakeups?: WakeupScope }>();
const slots = useSlots();
const phone = useIsMobile();
</script>

<template>
  <div v-if="(phone && cid) || slots.default" class="flex min-w-0 shrink-0 items-center gap-2 pb-1.5" data-composer-top>
    <OutlineButton v-if="phone" :cid="cid" place="composer" />
    <WakeupButton v-if="phone && wakeups" v-bind="wakeups" place="composer" />
    <slot />
  </div>
</template>
