<script setup lang="ts">
/** A run of system events folded into one line, "N 条系统事件" with the type icons it holds; unfolding lists each event line. */
import { $t } from "@/i18n";
import { Layers } from "lucide-vue-next";
import { computed, ref, watch } from "vue";
import type { MessageView } from "@/api/views";
import { groupAttention, groupIcons } from "@/lib/events";
import { messageAnchor } from "@/lib/forward";
import { soughtAnchor } from "@/lib/jump";
import { clock } from "@/lib/utils";
import FoldRow from "./FoldRow.vue";
import SystemEvent from "./SystemEvent.vue";

const props = defineProps<{ messages: MessageView[]; pid: string }>();
const icons = computed(() => groupIcons(props.messages));
const attention = computed(() => groupAttention(props.messages));
const last = computed(() => props.messages[props.messages.length - 1]);
const open = ref(false);
// A jump (?msg=<id>, the rail) to an event inside: unfold first so the jump finds it.
watch(
  soughtAnchor,
  (id) => {
    if (id && props.messages.some((m) => messageAnchor(m.id) === id)) open.value = true;
  },
  { immediate: true },
);
</script>

<template>
  <FoldRow v-model:open="open" :icon="Layers" :time="clock(last.created_at)" data-event-group>
    <span class="shrink-0 font-medium text-foreground/80">{{ $t("{n} 条系统事件", { n: messages.length }) }}</span>
    <span class="ml-1 inline-flex gap-[3px]" aria-hidden="true">
      <component :is="icon" v-for="(icon, i) in icons" :key="i" class="size-3" :stroke-width="1.8" />
    </span>
    <span v-for="a in attention" :key="a.label" :class="['shrink-0 rounded-[5px] px-1.5 text-[11.5px] leading-[18px]', a.cls]" data-group-attention>{{ a.label }}</span>
    <template #body>
      <div class="flex flex-col gap-2.5 py-1">
        <SystemEvent v-for="m in messages" :key="m.id" :message="m" :pid="pid" />
      </div>
    </template>
  </FoldRow>
</template>
