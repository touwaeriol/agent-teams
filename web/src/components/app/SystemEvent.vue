<script setup lang="ts">
/**
 * A platform message (meta.event) as one compact line: icon · type · title, a status tag, the time;
 * unfolding shows the full text and where it links. A deliverable comment keeps the user's words
 * in a quote under the line even when folded.
 */
import { $t } from "@/i18n";
import { computed, inject, ref } from "vue";
import { RouterLink } from "vue-router";
import type { EventMeta, MessageView } from "@/api/views";
import { messageText } from "@/lib/chat";
import { eventKind, eventLinks, eventOf, eventStatus } from "@/lib/events";
import { messageAnchor } from "@/lib/forward";
import { clock } from "@/lib/utils";
import { OPEN_AGENT } from "./agents/agents";
import FoldRow from "./FoldRow.vue";

const props = defineProps<{ message: MessageView; pid: string }>();
const ev = computed(() => eventOf(props.message) as EventMeta);
const kind = computed(() => eventKind(ev.value.type));
const title = computed(() => ev.value.title || props.message.content.split("\n", 1)[0]);
const status = computed(() => (ev.value.status ? eventStatus(ev.value.status) : null));
const links = computed(() => eventLinks(ev.value, props.pid));
const open = ref(false);
/** A sub-agent's result: its handle opens the run in the thread's 子代理 view. */
const openAgent = inject(OPEN_AGENT, null);
const agent = computed(() => (openAgent && ev.value.ref?.agent) || "");
</script>

<template>
  <FoldRow :id="messageAnchor(message.id)" v-model:open="open" :icon="kind.icon" :tone="kind.tone" :time="clock(message.created_at)" :data-event="ev.type">
    <span class="shrink-0 font-medium text-foreground/80">{{ kind.label }}</span>
    <span class="shrink-0 text-muted-foreground/60">·</span>
    <span class="min-w-0 truncate">{{ title }}</span>
    <span v-if="status" :class="['shrink-0 rounded-[5px] px-1.5 text-[11.5px] leading-[18px]', status.cls]">{{ status.label }}</span>
    <template #below>
      <blockquote v-if="ev.quote" class="ml-5 max-w-[calc(100%-1.25rem)] self-start whitespace-pre-wrap rounded-[10px] bg-raised px-3 py-1.5 text-[13.5px] leading-[22px]" data-event-quote>{{ ev.quote }}</blockquote>
    </template>
    <template #body>
      <p class="whitespace-pre-wrap text-[13.5px] leading-[22px] text-foreground">{{ messageText(message) }}</p>
      <div v-if="links.length || agent" class="mt-1.5 flex gap-3.5 text-xs">
        <RouterLink v-for="l in links" :key="l.to" :to="l.to" class="text-info hover:underline">{{ l.label }}</RouterLink>
        <button v-if="agent" type="button" class="text-info hover:underline" data-event-agent @click="openAgent?.(agent)">{{ $t("查看 {name}", { name: agent }) }}</button>
      </div>
    </template>
  </FoldRow>
</template>
