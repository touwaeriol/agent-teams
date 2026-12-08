<script setup lang="ts">
import { $t } from "@/i18n";
/** One question of an open AskCard: lettered options (推荐, descriptions) and a free 其他 line. */
import { Check, Mic } from "lucide-vue-next";
import { ref } from "vue";
import type { AskChoice, AskItem } from "@/api/views";
import { letter } from "@/lib/ask";
import { cn } from "@/lib/utils";
import { useVoiceTarget } from "../voice/useVoiceTarget";
import LetterBadge from "./LetterBadge.vue";

const props = defineProps<{ item: AskItem; choice: AskChoice; busy: boolean; who?: string }>();
const emit = defineEmits<{ pick: [label: string]; other: [text: string]; submit: [] }>();
// The composer's mic writes into 其他 while the cursor is (or just was) in it.
const otherEl = ref<HTMLInputElement | null>(null);
const { listening } = useVoiceTarget(otherEl, () => props.choice.other ?? "", (v) => emit("other", v));
</script>

<template>
  <fieldset class="flex min-w-0 flex-col gap-1.5" :disabled="busy">
    <legend class="mb-2 flex w-full items-start justify-between gap-3 text-[15px] leading-6 text-[#3D3B36]">
      <span>
        <span v-if="item.header" class="mr-2 rounded-md bg-[#F1EFEA] px-1.5 py-0.5 align-[2px] text-[11px] text-muted-foreground">{{ item.header }}</span>{{ item.question }}
      </span>
      <span v-if="who" class="shrink-0 pt-0.5 text-xs text-[#B4530B]">{{ $t("{who} · 等你回答", { who }) }}</span>
    </legend>
    <span v-if="item.multi_select" class="-mt-1 mb-1 text-xs text-muted-foreground">{{ $t("可多选") }}</span>
    <button
      v-for="(o, i) in item.options"
      :key="o.label"
      type="button"
      :role="item.multi_select ? 'checkbox' : 'radio'"
      :aria-checked="choice.selected.includes(o.label)"
      :class="cn('flex w-full items-start gap-3 rounded-xl px-3 py-2.5 text-left transition-colors', choice.selected.includes(o.label) ? 'bg-[#F1EFEA]' : 'hover:bg-[#F7F6F3]')"
      @click="emit('pick', o.label)"
    >
      <LetterBadge>{{ letter(i) }}</LetterBadge>
      <span class="flex min-w-0 flex-1 flex-col gap-0.5">
        <span class="flex flex-wrap items-center gap-2 text-sm font-medium">
          {{ o.label }}
          <span v-if="o.recommended" class="rounded-md bg-[#ECEAE4] px-1.5 py-px text-[11px] font-normal text-[#5E5B54]">{{ $t("推荐") }}</span>
        </span>
        <span v-if="o.description" class="text-[13px] leading-5 text-muted-foreground">{{ o.description }}</span>
      </span>
      <Check v-if="choice.selected.includes(o.label)" aria-hidden="true" class="mt-1.5 size-4 shrink-0 text-[#5E5B54]" :stroke-width="2" />
    </button>
    <label
      :class="cn('flex items-center gap-3 rounded-xl px-3 py-2 transition-shadow', choice.other ? 'bg-[#F1EFEA]' : '', listening && 'bg-[#2F6FDB]/5 ring-2 ring-[#2F6FDB]/50')"
      :data-listening="listening || undefined"
    >
      <LetterBadge>{{ letter(item.options.length) }}</LetterBadge>
      <input
        ref="otherEl"
        :value="choice.other ?? ''"
        :readonly="listening"
        :placeholder="$t('其他（自己写）')"
        :aria-label="$t('其他回答：{question}', { question: item.question })"
        class="min-w-0 flex-1 bg-transparent text-sm outline-none placeholder:text-muted-foreground/80"
        @input="emit('other', ($event.target as HTMLInputElement).value)"
        @keydown.enter="!$event.isComposing && !listening && emit('submit')"
      />
      <Mic v-if="listening" :aria-label="$t('语音正在输入到这里')" class="size-4 shrink-0 text-[#2F6FDB] motion-on:animate-pulse" :stroke-width="2.1" data-testid="ask-other-voice" />
    </label>
  </fieldset>
</template>
