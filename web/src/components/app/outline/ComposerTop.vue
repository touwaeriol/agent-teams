<script setup lang="ts">
// The row right above a chat's message box on phones, shared by the session, thread and
// coordinator chats: the outline button and, when given, the timer pill (`wakeups`) and the
// employees' browser (`pid`: whose conversation it is) and the sub-agents pill (`agents`) (the header has no room for them; from md up they sit in the header).
// Renders nothing from md up.
import { useSingleColumn } from "@/components/shell/nav";
import BrowserEntry from "@/components/browser/BrowserEntry.vue";
import AgentsPill from "../agents/AgentsPill.vue";
import WakeupButton from "../schedules/WakeupButton.vue";
import type { WakeupScope } from "../schedules/wakeups";
import OutlineButton from "./OutlineButton.vue";

defineProps<{ cid: string | undefined; pid?: string; wakeups?: WakeupScope; agents?: { tid: string; onOpen: () => void } }>();
const phone = useSingleColumn();
</script>

<template>
  <div v-if="phone && cid" class="hide-on-short-keyboard flex min-w-0 shrink-0 items-center gap-2 pb-1.5" data-composer-top>
    <OutlineButton v-if="phone" :cid="cid" place="composer" />
    <WakeupButton v-if="phone && wakeups" v-bind="wakeups" place="composer" />
    <BrowserEntry v-if="pid" :cid="cid" :pid="pid" place="composer" />
    <AgentsPill v-if="phone && agents" :tid="agents.tid" place="composer" @open="agents.onOpen" />
  </div>
</template>
