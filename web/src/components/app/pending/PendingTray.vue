<script setup lang="ts">
import { $t } from "@/i18n";
/**
 * The cards waiting for the user in this chat, above its message box: 「有 N 个待你处理」, who asks,
 * the locate arrow and 作答. The arrow stands on one card (the newest at first): each click goes up
 * to the next older one and wraps back to the newest, showing 「2/3」; a card already on screen only
 * flashes. 作答 opens the arrow's card in place with a ‹ i/N › pager (the arrow then only locates it,
 * so a half-typed answer stays); answering one steps to the next. A jump from elsewhere (a ?card=
 * link, the outline) that lands on a card moves the arrow there. Phones: one compact row that opens
 * a bottom sheet listing every card, with the arrow as a round button beside it.
 */
import { Hand } from "lucide-vue-next";
import { computed, onScopeDispose, ref, watch } from "vue";
import { useQuestions } from "@/api/queries";
import type { QuestionView } from "@/api/views";
import { useSubtreeActive } from "@/lib/active";
import { usePlace } from "@/lib/cardPlace";
import { flash, loadingOlder, onConversationJump, questionAnchor, useJumpToMessage } from "@/lib/jump";
import { useIsMobile } from "@/lib/media";
import { followIndex, locatable, nextUp, pendingCards, trayKind, trayLabel, trayLabels } from "@/lib/pending";
import LocateArrow from "./LocateArrow.vue";
import TrayCard from "./TrayCard.vue";

const props = defineProps<{ pid: string; cid: string; lead?: string; speaker?: string }>();
const active = useSubtreeActive();
const questions = useQuestions(() => props.cid);
const cards = computed(() => pendingCards(questions.data.value));
const labels = computed(() => trayLabels(cards.value, props.lead, props.speaker));
const phone = useIsMobile();

const open = ref(false);
const sheet = ref(false);
watch(active, (on) => !on && (sheet.value = false));
/** The arrow's card, also the one 作答 shows; `located` once the arrow (or a jump) has been there. */
const index = ref(0);
const located = ref(false);
const current = computed<QuestionView | undefined>(() => cards.value[index.value]);
let shown: string | undefined;
function select(i: number) {
  index.value = i;
  shown = current.value?.id;
}
watch(
  cards,
  (list) => {
    select(shown ? followIndex(list, shown, index.value) : Math.max(0, nextUp(list)));
    if (!list.length) sheet.value = open.value = false;
  },
  { immediate: true },
);
const page = (d: number) => select((index.value + d + cards.value.length) % cards.value.length);

/** Where the arrow goes on click: its own card until it has been there, then the next older one; open, only the card being answered. */
const target = computed(() => {
  const q = current.value;
  if (!q) return -1;
  if (open.value) return locatable(q) && trayKind(q) !== "plan" ? index.value : -1;
  return !located.value && locatable(q) ? index.value : nextUp(cards.value, q.id);
});
const targetCard = computed<QuestionView | undefined>(() => cards.value[target.value]);
const place = usePlace(() => targetCard.value && questionAnchor(targetCard.value.id));

const { jump, cancel } = useJumpToMessage(() => props.cid);
const paging = ref(false);
const busy = computed(() => paging.value && Boolean(loadingOlder(props.cid)));
async function locate(q: QuestionView) {
  sheet.value = false;
  paging.value = true;
  await jump({ question: q.id, at: q.created_at }); // says itself when the card is not there (and not when another jump took over)
  paging.value = false;
}
function step() {
  if (busy.value) return cancel();
  const q = targetCard.value;
  if (!q) return;
  const here = place.value === "here";
  select(target.value);
  located.value = true;
  const el = document.getElementById(questionAnchor(q.id));
  if (here && el) flash(el);
  else void locate(q);
}
// A jump from elsewhere that lands on one of these cards moves the arrow there.
onScopeDispose(
  onConversationJump(props.cid, (el) => {
    const i = cards.value.findIndex((q) => questionAnchor(q.id) === el.id);
    if (i < 0) return;
    select(i);
    located.value = true;
  }),
);

const arrow = computed(() => {
  const many = cards.value.length > 1;
  const seq = !many || open.value ? "" : located.value ? `${index.value + 1}/${cards.value.length}` : String(cards.value.length);
  if (busy.value) return { place: "busy" as const, text: $t("再点取消"), seq, title: $t("正在加载更早的消息，再点取消") };
  const text = place.value === "here" ? $t("在屏幕上") : many && !open.value ? "" : $t("定位");
  return { place: place.value, text, seq, title: $t("定位到：{label}", { label: targetCard.value ? trayLabel(targetCard.value, props.lead, props.speaker) : "" }) };
});
const LINK = "rounded-md px-1.5 py-0.5 text-[13px] text-[#B4530B] hover:bg-[#FBE9DA]";
</script>

<template>
  <template v-if="cards.length">
    <button
      v-if="phone"
      type="button"
      class="flex h-10 min-w-0 flex-1 items-center gap-2 rounded-xl border border-[#F0C9A8] bg-[#FFF9F4] px-3 text-[13px]"
      data-pending-tray
      @click="sheet = true"
    >
      <Hand class="size-4 shrink-0 text-[#B4530B]" :stroke-width="1.8" />
      <span class="truncate">{{ $t("有 {n} 个待你处理", { n: cards.length }) }}</span>
      <span class="ml-auto shrink-0 font-medium text-[#B4530B]">{{ $t("作答") }}</span>
    </button>
    <LocateArrow v-if="phone && targetCard" v-bind="arrow" round @click="step" />
    <section v-else :aria-label="$t('待你处理')" class="min-w-0 flex-1 rounded-xl border border-[#F0C9A8] bg-[#FFF9F4] px-3 py-2" data-pending-tray>
      <div class="flex flex-wrap items-center gap-x-2 gap-y-1 text-[13px]">
        <Hand class="size-4 shrink-0 text-[#B4530B]" :stroke-width="1.8" />
        <span class="font-medium">{{ $t("有 {n} 个待你处理", { n: cards.length }) }}</span>
        <span v-for="l in labels" :key="l" class="rounded-md border border-[#F3E2D3] bg-white px-1.5 text-xs leading-5 text-[#B4530B]">{{ l }}</span>
        <span class="ml-auto flex items-center gap-1">
          <span v-if="open && cards.length > 1" class="flex items-center tabular-nums text-muted-foreground" data-pager>
            <button type="button" :aria-label="$t('上一张')" :class="LINK" @click="page(-1)">‹</button>
            {{ index + 1 }}/{{ cards.length }}
            <button type="button" :aria-label="$t('下一张')" :class="LINK" @click="page(1)">›</button>
          </span>
          <LocateArrow v-if="targetCard" v-bind="arrow" @click="step" />
          <button type="button" :class="LINK" :aria-expanded="open" @click="open = !open">{{ open ? $t("收起") : $t("作答") }}</button>
        </span>
      </div>
      <div v-if="open && current" class="scroll-thin mt-2 max-h-[min(50vh,440px)] overflow-y-auto border-t border-[#F3E2D3] pt-2.5">
        <TrayCard :key="current.id" :pid="pid" :cid="cid" :question="current" :lead="lead" @locate="locate(current)" />
      </div>
    </section>
    <el-drawer v-if="phone && active" v-model="sheet" direction="btt" size="78%" append-to-body :with-header="false" class="!rounded-t-2xl" body-class="!p-0">
      <div class="flex h-full flex-col">
        <div class="mx-auto mt-2 h-1 w-9 shrink-0 rounded bg-input" />
        <h2 class="shrink-0 px-4 pb-2 pt-3 text-[15px] font-semibold">{{ $t("有 {n} 个待你处理", { n: cards.length }) }}</h2>
        <ul class="scroll-thin min-h-0 flex-1 divide-y divide-[#F3E2D3] overflow-y-auto px-4 pb-6" data-pending-sheet>
          <li v-for="q in cards" :key="q.id" class="flex flex-col gap-2 py-3">
            <span class="text-xs text-[#B4530B]">{{ trayLabel(q, lead, speaker) }}</span>
            <TrayCard :pid="pid" :cid="cid" :question="q" :lead="lead" @locate="locate(q)" />
            <button v-if="locatable(q) && trayKind(q) !== 'plan'" type="button" class="h-10 rounded-lg border border-input text-[13px]" @click="locate(q)">{{ $t("在对话中查看") }}</button>
          </li>
        </ul>
      </div>
    </el-drawer>
  </template>
</template>
