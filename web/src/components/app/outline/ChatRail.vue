<script setup lang="ts">
import { $t } from "@/i18n";
/**
 * The user-message rail: one tick per turn of yours, evenly spaced down the right edge of the
 * chat (merged when closer than 7px), darker and bracketed where you are, paler where the
 * messages are not loaded yet, an orange dot where a card waits on you. Hovering shows the
 * turn (or the merged turns); clicking jumps there.
 */
import { Paperclip } from "lucide-vue-next";
import { computed, onBeforeUnmount, ref, watch } from "vue";
import { flattenMessages, useMessages, useQuestions, useUserTurns } from "@/api/queries";
import { useSubtreeActive } from "@/lib/active";
import { useJumpToMessage } from "@/lib/jump";
import { pendingTurns, railTicks, turnTime, type RailTick } from "@/lib/turns";
import { setOutlineOpen, visibleTurns } from "./state";

const props = defineProps<{ cid: string }>();
const active = useSubtreeActive();
const turnsQuery = useUserTurns(() => props.cid);
const turns = computed(() => turnsQuery.data.value ?? []);
const questions = useQuestions(() => props.cid);
const messages = useMessages(() => props.cid);
const { jump } = useJumpToMessage(() => props.cid);

/** Tick height (px): a tick's y is its top. */
const TICK = 9;
/** Merged turns listed in the hover card before 打开大纲. */
const PEEK_ROWS = 6;

const el = ref<HTMLElement | null>(null);
const height = ref(0);
// Hover card: stays while the pointer moves from the tick into it; cleared when deactivated.
const peek = ref<number | null>(null);
let hide: ReturnType<typeof setTimeout> | undefined;

watch(
  [active, el] as const,
  ([on, node], _prev, onCleanup) => {
    if (!on || !node) return;
    const measure = () => (height.value = node.clientHeight);
    measure();
    let sizer: ResizeObserver | undefined;
    if (typeof ResizeObserver !== "undefined") {
      sizer = new ResizeObserver(measure);
      sizer.observe(node);
    }
    onCleanup(() => {
      sizer?.disconnect();
      clearTimeout(hide);
      peek.value = null;
    });
  },
  { immediate: true, flush: "post" },
);

const ticks = computed(() => railTicks(turns.value.length, Math.max(0, height.value - TICK)));
const pending = computed(() => pendingTurns(turns.value, questions.data.value));
const oldest = computed(() => Number(flattenMessages(messages.data.value)[0]?.id ?? Infinity));
const onScreen = computed(() => new Set(visibleTurns(props.cid)));
const range = (t: RailTick) => turns.value.slice(t.from, t.to + 1);
const look = computed(() =>
  ticks.value.map((t) => {
    const list = range(t);
    return {
      multi: t.to > t.from,
      pale: list[list.length - 1].id < oldest.value,
      pending: list.some((x) => pending.value.has(x.id)),
      active: list.some((x) => onScreen.value.has(x.id)),
    };
  }),
);
const bracket = computed(() => {
  const on = ticks.value.filter((_, k) => look.value[k].active);
  return on.length ? { top: on[0].y - 1, height: on[on.length - 1].y - on[0].y + TICK + 2 } : null;
});

const show = (k: number) => {
  clearTimeout(hide);
  peek.value = k;
};
const leave = () => {
  clearTimeout(hide);
  hide = setTimeout(() => (peek.value = null), 160);
};
onBeforeUnmount(() => clearTimeout(hide));
const peekTick = computed(() => (peek.value === null ? null : ticks.value[peek.value]));
const peekTop = computed(() => (peekTick.value ? Math.max(0, Math.min(peekTick.value.y - 14, height.value - 140)) : 0));

function go(id: number) {
  peek.value = null;
  void jump({ message: id });
}
function outline() {
  peek.value = null;
  setOutlineOpen(props.cid, true);
}
const label = (t: RailTick) =>
  t.to > t.from ? $t("第 {from}–{to} 轮", { from: t.from + 1, to: t.to + 1 }) : $t("第 {n} 轮：{text}", { n: t.from + 1, text: turns.value[t.from].preview });
</script>

<template>
  <nav ref="el" :aria-label="$t('用户消息导航')" class="pointer-events-none z-[5] w-[30px]" data-chat-rail>
    <template v-if="turns.length">
      <button
        v-for="(t, k) in ticks"
        :key="`${t.from}-${t.to}`"
        type="button"
        :aria-label="label(t)"
        class="group pointer-events-auto absolute right-1 flex h-[9px] w-[22px] items-center justify-end"
        :style="{ top: `${t.y}px` }"
        :data-active="look[k].active || undefined"
        :data-pending="look[k].pending || undefined"
        @mouseenter="show(k)"
        @mouseleave="leave"
        @focus="show(k)"
        @blur="leave"
        @click="go(turns[t.from].id)"
      >
        <span v-if="look[k].pending" class="absolute right-5 size-[5px] rounded-full bg-[#C8622A]" />
        <i
          :class="[
            'block rounded-sm transition-all group-hover:w-[18px] group-hover:bg-foreground',
            look[k].multi ? 'h-[3px] w-3' : 'h-0.5 w-2.5',
            look[k].active ? '!w-4 bg-foreground' : look[k].pale ? 'bg-muted-foreground/25' : 'bg-muted-foreground/45',
          ]"
        />
      </button>
      <span v-if="bracket" class="absolute right-px w-0.5 rounded-sm bg-[#C8622A] transition-all" :style="{ top: `${bracket.top}px`, height: `${bracket.height}px` }" />
      <div
        v-if="peekTick"
        class="pointer-events-auto absolute right-[42px] w-[280px] rounded-[10px] border bg-popover px-3 py-2 text-[12.5px] shadow-[0_8px_28px_rgba(0,0,0,0.14)]"
        :style="{ top: `${peekTop}px` }"
        data-rail-peek
        @mouseenter="show(peek!)"
        @mouseleave="leave"
      >
        <template v-if="peekTick.from === peekTick.to">
          <div class="flex gap-2 text-[11.5px] text-muted-foreground">
            <span>{{ turnTime(turns[peekTick.from].created_at) }}</span>
            <span>{{ $t("第 {n} 轮", { n: peekTick.from + 1 }) }}</span>
            <span v-if="turns[peekTick.from].attachments" class="ml-auto flex items-center gap-0.5"><Paperclip class="size-3" />{{ turns[peekTick.from].attachments }}</span>
          </div>
          <button type="button" class="at-wrap mt-0.5 line-clamp-3 w-full text-left leading-[1.55]" @click="go(turns[peekTick.from].id)">
            <template v-if="turns[peekTick.from].preview">{{ turns[peekTick.from].preview }}</template>
            <span v-else class="text-muted-foreground">{{ $t("（只有附件）") }}</span>
          </button>
        </template>
        <template v-else>
          <div class="flex gap-2 text-[11.5px] text-muted-foreground">
            <span>{{ $t("第 {from}–{to} 轮", { from: peekTick.from + 1, to: peekTick.to + 1 }) }}</span>
            <span class="ml-auto">{{ $t("{n} 条 · 刻度已合并", { n: peekTick.to - peekTick.from + 1 }) }}</span>
          </div>
          <div class="-mx-1.5 mt-1 flex flex-col">
            <button
              v-for="x in range(peekTick).slice(0, PEEK_ROWS)"
              :key="x.id"
              type="button"
              class="flex gap-2 rounded-md px-1.5 py-1 text-left hover:bg-accent"
              @click="go(x.id)"
            >
              <time class="w-[34px] shrink-0 text-[11px] text-muted-foreground">{{ turnTime(x.created_at).slice(6) }}</time>
              <span class="truncate">{{ x.preview || $t("（附件）") }}</span>
            </button>
            <button v-if="peekTick.to - peekTick.from + 1 > PEEK_ROWS" type="button" class="flex gap-2 rounded-md px-1.5 py-1 text-left text-muted-foreground hover:bg-accent" @click="outline">
              <span class="w-[34px] shrink-0" />
              {{ $t("还有 {n} 条 · 打开大纲", { n: peekTick.to - peekTick.from + 1 - PEEK_ROWS }) }}
            </button>
          </div>
        </template>
        <p v-if="range(peekTick)[0].id < oldest" class="mt-1 text-[11px] text-[#B4530B]">{{ $t("还没加载 · 点击会先加载更早的消息再跳过去") }}</p>
      </div>
    </template>
  </nav>
</template>
