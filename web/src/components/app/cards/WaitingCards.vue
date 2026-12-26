<script setup lang="ts">
/**
 * 等你处理的卡片清单（首页、统筹、收件箱、任务页共用）：
 * - 覆盖全部 WaitingItem.kind：提问、审批、验收就地处理，其余给直达按钮；
 * - 自带标题和数字，没有事项时整块不渲染；items 由外部传入，组件自己不拉等待列表；
 * - `collapsed`（首页）：每条一行，可就地处理的点开回答，其余直接给操作按钮。
 */
import { ChevronDown, ChevronRight } from "lucide-vue-next";
import { computed, ref } from "vue";
import { RouterLink } from "vue-router";
import type { ThreadView, WaitingItem } from "@/api/views";
import { useSingleColumn } from "@/components/shell/nav";
import { $t } from "@/i18n";
import { questionAnchor } from "@/lib/jump";
import { timeAgo } from "@/lib/utils";
import type { CardVariant } from "./variant";
import {
  provideAnswered,
  waitingAnchorId,
  waitingItemUrl,
  waitingKindOf,
  waitingProjectSource,
  waitingSourceTitle,
  waitingSourceUrl,
} from "./waiting";
import WaitingItemBody from "./WaitingItemBody.vue";

const props = withDefaults(
  defineProps<{
    items: WaitingItem[];
    collapsed?: boolean;
    /** Built-in heading + count (default true); callers with their own tab bar / divider (Inbox, CoordinatorChat) can pass false. */
    heading?: boolean;
    /** Include project_name in the source line (cross-project Inbox). */
    showProject?: boolean;
    /** Omit the source line above each card (inside a single task's detail). */
    hideSource?: boolean;
    /** Optional already-loaded ThreadView (Task detail). */
    thread?: ThreadView;
    /** Optional project threads list for fallback titles. */
    threads?: ThreadView[];
    /** Optional prefix for DOM card anchors (CoordinatorChat). */
    anchor?: string;
  }>(),
  {
    collapsed: false,
    heading: true,
    showProject: false,
    hideSource: false,
    thread: undefined,
    threads: () => [],
    anchor: "",
  },
);

if (!props.hideSource) provideAnswered();

const phone = useSingleColumn();
const variant = computed<CardVariant>(() => (phone.value ? "mobile" : "soft"));
const spec = (i: WaitingItem) => waitingKindOf(i.kind);
const itemAnchor = (i: WaitingItem) => waitingAnchorId(i, props.anchor, props.hideSource);
/** ReviewCard carries its own `q-<anchor>` id; every other item puts the anchor on the outer section. */
const outerAnchor = (i: WaitingItem) => (i.kind === "acceptance" ? undefined : questionAnchor(itemAnchor(i)));
const collapsedSource = (i: WaitingItem) => {
  if (props.showProject) return waitingProjectSource(i);
  return i.thread_no !== null ? waitingSourceTitle(i, props.threads) : "";
};

const opened = ref<string | null>(null);
const toggle = (id: string) => (opened.value = opened.value === id ? null : id);
</script>

<template>
  <div v-if="items.length" class="flex flex-col gap-2.5" data-waiting-cards>
    <h2 v-if="heading" class="flex items-center gap-1.5 text-[14px] font-semibold text-foreground">
      {{ $t("等你处理") }}
      <span class="flex h-[18px] min-w-[18px] items-center justify-center rounded-full bg-warn px-1.5 text-[11px] font-semibold tabular-nums text-white">{{ items.length }}</span>
    </h2>
    <div v-if="collapsed" class="divide-y overflow-hidden rounded-xl border bg-panel">
      <section v-for="i in items" :key="i.id">
        <template v-if="spec(i).inline">
          <button
            type="button"
            class="flex w-full items-center gap-3 px-4 py-3 text-left hover:bg-raised/50"
            :aria-expanded="opened === i.id"
            data-waiting-row
            @click="toggle(i.id)"
          >
            <component :is="spec(i).icon" :class="['size-[18px] shrink-0', spec(i).tone]" :stroke-width="1.8" aria-hidden="true" />
            <span class="min-w-0 flex-1">
              <span v-if="opened !== i.id" class="block truncate text-sm font-medium leading-5">{{ i.title }}</span>
              <span class="block truncate text-xs leading-5 text-muted-foreground">
                <span :class="spec(i).tone">{{ i.detail || spec(i).label }}</span>
                <template v-if="collapsedSource(i)"> · {{ collapsedSource(i) }}</template>
                · {{ timeAgo(i.at) }}
              </span>
            </span>
            <ChevronDown :class="['size-4 shrink-0 text-muted-foreground transition-transform', opened === i.id || '-rotate-90']" :stroke-width="1.8" aria-hidden="true" />
          </button>
          <div v-if="opened === i.id" class="flex flex-col gap-2 px-3 pb-3 page-sm:px-4 page-sm:pb-4">
            <WaitingItemBody :item="i" :variant="variant" :thread="thread" :anchor="itemAnchor(i)" />
            <RouterLink :to="waitingItemUrl(i)" class="self-start px-1 text-xs text-muted-foreground hover:text-foreground">
              {{ i.thread_no === null ? $t("去统筹里看") : spec(i).actionLabel }}
            </RouterLink>
          </div>
        </template>
        <div v-else class="flex items-center gap-3 px-4 py-3 hover:bg-raised/50" data-waiting-row>
          <component :is="spec(i).icon" :class="['size-[18px] shrink-0', spec(i).tone]" :stroke-width="1.8" aria-hidden="true" />
          <RouterLink :to="waitingItemUrl(i)" class="min-w-0 flex-1">
            <span class="block truncate text-sm font-medium leading-5">{{ i.title }}</span>
            <span class="block truncate text-xs leading-5 text-muted-foreground">
              <span :class="spec(i).tone">{{ i.detail || spec(i).label }}</span>
              <template v-if="collapsedSource(i)"> · {{ collapsedSource(i) }}</template>
              · {{ timeAgo(i.at) }}
            </span>
          </RouterLink>
          <RouterLink
            :to="waitingItemUrl(i)"
            class="inline-flex h-8 shrink-0 items-center gap-1 rounded-lg border border-input bg-panel px-2.5 text-xs font-medium text-foreground hover:bg-raised"
            data-waiting-direct
          >
            {{ spec(i).actionLabel }}<ChevronRight class="size-3.5 text-muted-foreground" :stroke-width="1.8" />
          </RouterLink>
        </div>
      </section>
    </div>
    <div v-else class="flex flex-col gap-4">
      <section v-for="i in items" :key="i.id" :id="outerAnchor(i)" class="flex flex-col gap-1.5">
        <div v-if="!hideSource && showProject" class="flex items-center gap-2 px-1 text-xs text-muted-foreground" data-card-source>
          <span class="min-w-0 flex-1 truncate">
            <b :class="spec(i).tone">{{ spec(i).label }}</b> · {{ waitingProjectSource(i) }} · {{ timeAgo(i.at) }}
          </span>
          <RouterLink v-if="spec(i).inline" :to="waitingItemUrl(i)" class="shrink-0 hover:text-foreground">
            {{ i.thread_no === null ? $t("去对话里看") : spec(i).actionLabel }}
          </RouterLink>
        </div>
        <p v-else-if="!hideSource" class="flex min-w-0 items-center gap-1.5 px-1 text-xs text-muted-foreground" data-card-source>
          <component :is="spec(i).icon" :class="['size-3.5 shrink-0', spec(i).tone]" :stroke-width="1.9" aria-hidden="true" />
          <RouterLink :to="waitingSourceUrl(i)" class="min-w-0 truncate font-medium text-foreground/85 hover:underline">{{ waitingSourceTitle(i, threads) }}</RouterLink>
          <span class="shrink-0">· {{ i.detail || spec(i).label }} · {{ timeAgo(i.at) }}</span>
        </p>
        <WaitingItemBody :item="i" :variant="variant" :thread="thread" :anchor="itemAnchor(i)" />
      </section>
    </div>
  </div>
</template>
