<script setup lang="ts">
import { $t } from "@/i18n";
/**
 * The two round buttons floating at the bottom right of a chat (over the messages, taking no
 * room): 待处理 with the number of waiting cards (lib/pendingSteps: newest first, then up; a
 * bubble says which one it reached), and 回到底部 while the reader does not follow the bottom
 * (useChatScroll's own state), with a blue dot once something new came in. Under the rail's hover
 * card (z-[5]). Sizes: 40 px buttons from md up; in one column 38 px, or the touch minimum on phones (FAB_PHONE; ChatViewport's
 * fabSpace keeps the chat's end clear). They ride up with the on-screen keyboard (the chat area shrinks above it) and
 * step aside only when the area gets too short (.at-fab-host, index.css).
 * Their distance from the bottom (bottom-3 / bottom-4) counts on the page's content area keeping its pb-6 under the chat.
 */
import { ArrowDown, Hand } from "lucide-vue-next";
import { computed, inject, onBeforeUnmount, ref, watch } from "vue";
import { routerKey } from "vue-router";
import { flattenMessages, useMessages } from "@/api/queries";
import type { QuestionView } from "@/api/views";
import { useSingleColumn } from "@/components/shell/nav";
import { questionAnchor } from "@/lib/jump";
import { cardLabel } from "@/lib/pending";
import { usePendingSteps } from "@/lib/pendingSteps";
import { cn } from "@/lib/utils";
import Spin from "../Spin.vue";
import { isFollowing } from "./state";

const props = defineProps<{
  cid: string;
  box: HTMLElement | null;
  cards: QuestionView[];
  lead?: string;
  speaker?: string;
  names?: Record<string, string>;
  links?: Record<string, string>;
}>();
const router = inject(routerKey, null);
const phone = useSingleColumn();
const steps = usePendingSteps(() => props.cid, () => props.cards);
const label = (q: QuestionView) => props.names?.[q.id] ?? cardLabel(q, props.lead, props.speaker);

const tip = ref("");
let tipTimer: ReturnType<typeof setTimeout> | undefined;
async function step() {
  const next = steps.target.value;
  const link = next ? props.links?.[next.id] : undefined;
  if (!steps.busy.value && next && link && router && !document.getElementById(questionAnchor(next.id))) {
    void router.push(link);
    return;
  }
  const here = steps.onScreen.value;
  const q = await steps.step();
  if (!q || steps.current.value !== q.id) return;
  tip.value = `${steps.at.value + 1}/${props.cards.length} · ${here ? $t("在屏幕上") : label(q)}`;
  clearTimeout(tipTimer);
  tipTimer = setTimeout(() => (tip.value = ""), 1500);
}
onBeforeUnmount(() => clearTimeout(tipTimer));
const pendingTitle = computed(() =>
  steps.busy.value
    ? $t("正在加载更早的消息，再点取消")
    : $t("待处理 {n} 张 · 下一张：{label}", { n: props.cards.length, label: steps.target.value ? label(steps.target.value) : "" }),
);

// 回到底部 and its dot: something new arrived (the newest message changed) while not following.
const following = computed(() => isFollowing(props.cid));
const messages = useMessages(() => props.cid);
const newest = computed(() => flattenMessages(messages.data.value).at(-1)?.id);
const fresh = ref(false);
watch(newest, (id, was) => id !== was && was !== undefined && !following.value && (fresh.value = true));
watch(following, (on) => on && (fresh.value = false));
watch(
  () => props.cid,
  () => (fresh.value = false),
);
function toBottom() {
  steps.cancel(); // any jump still loading older pages here (this button, the rail, a ?card= link)
  props.box?.scrollTo({ top: props.box.scrollHeight, behavior: "smooth" }); // the chat's scroll listener resumes following
}

const ROUND = "relative flex items-center justify-center rounded-full border shadow-[0_4px_14px_rgba(31,30,28,0.14)] transition-[opacity,transform] duration-200";
const size = computed(() => (phone.value ? "size-[--fab]" : "size-10"));
</script>

<template>
  <div :class="cn('pointer-events-none absolute z-[4] flex flex-col items-end', phone ? 'bottom-3 right-3 gap-2' : 'bottom-4 right-[52px] gap-2.5')" data-chat-fab>
    <button
      v-if="cards.length"
      type="button"
      :title="pendingTitle"
      :aria-label="pendingTitle"
      :class="
        cn(
          ROUND,
          size,
          'pointer-events-auto border-brand/35 bg-panel [background-image:linear-gradient(hsl(var(--brand)/0.08),hsl(var(--brand)/0.08))] text-warn hover:[background-image:linear-gradient(hsl(var(--brand)/0.14),hsl(var(--brand)/0.14))]',
          steps.onScreen.value && 'border-dashed',
        )
      "
      :data-state="steps.busy.value ? 'busy' : steps.onScreen.value ? 'here' : 'away'"
      data-fab-pending
      @click="step"
    >
      <Spin v-if="steps.busy.value" color="hsl(var(--muted-foreground))" :size="12" />
      <Hand v-else class="size-[18px]" :stroke-width="1.9" />
      <span
        class="absolute -right-1.5 -top-1.5 flex h-[18px] min-w-[18px] items-center justify-center rounded-full bg-warn px-1 text-[11px] font-semibold tabular-nums text-white ring-2 ring-background"
        data-fab-count
        >{{ cards.length > 99 ? "99+" : cards.length }}</span
      >
      <span v-if="tip" class="absolute right-full top-1/2 mr-2 -translate-y-1/2 whitespace-nowrap rounded-lg bg-foreground px-2 py-0.5 text-xs text-background" role="status" data-fab-tip>{{
        tip
      }}</span>
    </button>
    <button
      type="button"
      :title="$t('回到底部')"
      :aria-label="$t('回到底部')"
      :tabindex="following ? -1 : 0"
      :class="
        cn(ROUND, size, 'border-border bg-panel text-foreground hover:bg-raised', following ? 'translate-y-1.5 opacity-0' : 'pointer-events-auto opacity-100')
      "
      :aria-hidden="following"
      data-fab-bottom
      @click="toBottom"
    >
      <ArrowDown class="size-[18px]" :stroke-width="2" />
      <span v-if="fresh && !following" class="absolute right-0 top-0 size-2 rounded-full bg-info ring-2 ring-background" data-fab-dot />
    </button>
  </div>
</template>
