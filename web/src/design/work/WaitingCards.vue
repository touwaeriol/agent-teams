<script setup lang="ts">
/**
 * 一个项目里等你处理的卡片：提问、审批、验收，就地回答，答案直接送到提问的那个任务的组长。
 * `collapsed`（首页）：每条一行，点开才是卡片；`threadNo`：只要这一个任务的（任务页自己，不再写来自哪个任务）；
 * `tasksOnly`（统筹聊天末尾）：不要统筹自己问的，它们已经在聊天里了。没有等你的事时什么也不显示。
 * `anchor`：卡片锚点的前缀，同一屏上聊天里也画着这张卡时用，手形按钮靠它定位。
 */
import { ChevronDown, CircleCheck, MessageCircleQuestion, ShieldCheck } from "lucide-vue-next";
import { computed, ref, type Component } from "vue";
import { RouterLink } from "vue-router";
import type { ThreadView } from "@/api/views";
import ReviewCard from "@/components/app/cards/ReviewCard.vue";
import type { CardVariant } from "@/components/app/cards/variant";
import WaitingCard from "@/components/app/cards/WaitingCard.vue";
import { useSingleColumn } from "@/components/shell/nav";
import { questionAnchor, REVIEW_CARD } from "@/lib/jump";
import { showReviewCard } from "@/lib/present";
import { timeAgo } from "@/lib/utils";
import { provideAnswered, reviewItem, useWaitingItems, type WaitingItem } from "./waiting";

const props = withDefaults(defineProps<{ pid: string; collapsed?: boolean; threadNo?: number; thread?: ThreadView; tasksOnly?: boolean; anchor?: string }>(), { threadNo: undefined, thread: undefined, anchor: "" });
const { items: all, threads } = useWaitingItems(() => props.pid);
const items = computed<WaitingItem[]>(() => {
  if (props.threadNo === undefined) {
    const list = props.tasksOnly ? all.value.filter((i) => i.no !== null) : all.value;
    return props.tasksOnly ? [...list].reverse() : list; // 聊天里最新的在最下面
  }
  const mine = all.value.filter((i) => i.no === props.threadNo && i.kind !== "review");
  const t = props.thread ?? threads.value.find((x) => x.no === props.threadNo);
  return [...(t && showReviewCard(t) ? [reviewItem(t)] : []), ...(t?.counts.waiting === 0 ? [] : mine)];
});
if (props.threadNo === undefined) provideAnswered();

const phone = useSingleColumn();
const variant = computed<CardVariant>(() => (phone.value ? "mobile" : "soft"));
const ICON: Record<WaitingItem["kind"], [Component, string]> = {
  question: [MessageCircleQuestion, "text-warn"],
  approval: [ShieldCheck, "text-info"],
  review: [CircleCheck, "text-[#7A4FD1] dark:text-[#B9A2F5]"],
};
const titleOf = (no: number | null) => (no === null ? "统筹" : `#${no} ${threads.value.find((t) => t.no === no)?.title ?? ""}`);
const linkOf = (no: number | null) => (no === null ? `/projects/${props.pid}` : `/projects/${props.pid}/threads/${no}`);
const leadName = (no: number | null) => threads.value.find((t) => t.no === no)?.members.find((m) => m.tier === "lead")?.name;
/** 验收卡片自己带锚点（?card=review）；其余的锚点在外面这层。 */
const cardAnchor = (i: WaitingItem) => (i.kind === "review" ? undefined : questionAnchor(props.anchor + i.key));
const reviewAnchor = (i: WaitingItem) => (props.threadNo !== undefined ? REVIEW_CARD : props.anchor + i.key);

const opened = ref<string | null>(null);
const toggle = (key: string) => (opened.value = opened.value === key ? null : key);
</script>

<template>
  <h2 v-if="collapsed && items.length" class="-mb-1.5 flex items-center gap-1.5 text-[14px] font-semibold">等你处理<span class="flex h-[18px] min-w-[18px] items-center justify-center rounded-full bg-[#C2570C] px-1.5 text-[11px] font-semibold tabular-nums text-white" data-home-waiting>{{ items.length }}</span></h2>
  <div v-if="items.length" :class="collapsed ? 'overflow-hidden rounded-xl border bg-panel' : 'flex flex-col gap-4'" data-waiting-cards>
    <template v-for="i in items" :key="i.key">
      <section v-if="collapsed" class="border-b last:border-b-0">
        <button type="button" class="flex w-full items-center gap-3 px-4 py-3 text-left hover:bg-raised/50" :aria-expanded="opened === i.key" data-waiting-row @click="toggle(i.key)">
          <component :is="ICON[i.kind][0]" :class="['size-[18px] shrink-0', ICON[i.kind][1]]" :stroke-width="1.8" aria-hidden="true" />
          <span class="min-w-0 flex-1">
            <!-- Opened, the card below says the question itself; the row only keeps where it comes from. -->
            <span v-if="opened !== i.key" class="block truncate text-sm font-medium leading-5">{{ i.title }}</span>
            <span class="block truncate text-xs leading-5 text-muted-foreground"><span :class="ICON[i.kind][1]">{{ i.what }}</span><template v-if="i.no !== null"> · {{ titleOf(i.no) }}</template> · {{ timeAgo(i.at) }}</span>
          </span>
          <ChevronDown :class="['size-4 shrink-0 text-muted-foreground transition-transform', opened === i.key || '-rotate-90']" :stroke-width="1.8" aria-hidden="true" />
        </button>
        <div v-if="opened === i.key" class="flex flex-col gap-2 px-3 pb-3 page-sm:px-4 page-sm:pb-4">
          <ReviewCard v-if="i.thread" :thread="i.thread" :variant="variant" :anchor="reviewAnchor(i)" />
          <WaitingCard v-else :cid="i.cid" :pid="pid" :question="i.question" :variant="variant" :lead-name="leadName(i.no)" />
          <RouterLink :to="linkOf(i.no)" class="self-start px-1 text-xs text-muted-foreground hover:text-foreground">{{ i.no === null ? "去统筹里看" : "看这个任务" }}</RouterLink>
        </div>
      </section>
      <section v-else :id="cardAnchor(i)" class="flex flex-col gap-1.5">
        <p v-if="threadNo === undefined" class="flex min-w-0 items-center gap-1.5 px-1 text-xs text-muted-foreground" data-card-source>
          <component :is="ICON[i.kind][0]" :class="['size-3.5 shrink-0', ICON[i.kind][1]]" :stroke-width="1.9" aria-hidden="true" />
          <RouterLink :to="linkOf(i.no)" class="min-w-0 truncate font-medium text-foreground/85 hover:underline">{{ titleOf(i.no) }}</RouterLink>
          <span class="shrink-0">· {{ i.no === null ? "提问" : i.what }} · {{ timeAgo(i.at) }}</span>
        </p>
        <ReviewCard v-if="i.thread" :thread="i.thread" :variant="variant" :anchor="reviewAnchor(i)" />
        <WaitingCard v-else :cid="i.cid" :pid="pid" :question="i.question" :variant="variant" :lead-name="leadName(i.no)" />
      </section>
    </template>
  </div>
</template>
