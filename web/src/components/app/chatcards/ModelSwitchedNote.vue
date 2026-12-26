<script setup lang="ts">
/** The quiet line left when the lead's / coordinator's model was switched (#143): to what, and whether the session went on or a new one took the transcript. */
import type { MessageView } from "@/api/views";
import { switchedText } from "@/lib/modelSwitch";
import { personName } from "@/lib/people";

defineProps<{ message: MessageView }>();
</script>

<template>
  <p class="flex items-center justify-center gap-2 text-center text-xs text-muted-foreground" data-testid="model-switched">
    <span class="h-px w-8 shrink-0 bg-[#E7E4DD]" />
    {{ switchedText(personName(message.meta.employee ?? message.author), message.meta.model_switch ?? {}) }}
    <span class="h-px w-8 shrink-0 bg-[#E7E4DD]" />
  </p>
</template>
