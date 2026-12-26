<script setup lang="ts">
/** Inbox "动态" tab: paginated `GET /api/me/feed`, unread indicators, and `POST /api/me/feed/seen` preserving raw microsecond timestamps. */
import { CheckCheck, Inbox } from "lucide-vue-next";
import { computed, ref, watch } from "vue";
import { RouterLink } from "vue-router";
import { inbox as inboxActions } from "@/api/actions";
import { errorText, useAction } from "@/api/mutations";
import { keys, useMyFeed } from "@/api/queries";
import type { FeedEntry } from "@/api/views";
import EmptyState from "@/components/common/EmptyState.vue";
import GroupedList from "@/components/common/GroupedList.vue";
import ListRow from "@/components/common/ListRow.vue";
import Loading from "@/components/common/Loading.vue";
import PullToRefresh from "@/components/common/PullToRefresh.vue";
import { $t } from "@/i18n";
import { plainDetailOf, plainTitleOf } from "@/lib/words";
import { compareIsoNano, feedEntryMeta, feedEntryUrl, feedKindOf, groupFeedDays, isFeedUnread } from "./feed";

const props = defineProps<{ list?: boolean }>();
const feed = useMyFeed();
const firstPage = computed(() => feed.data.value?.pages[0]);
const items = computed<FeedEntry[]>(() => (feed.data.value?.pages ?? []).flatMap((p) => p.items ?? []));
const days = computed(() => groupFeedDays(items.value));

// Keep the initial seen_at snapshot while reading this tab so unread dots stay visible until the user clicks "全部标为已读" or re-enters,
// while automatically advancing server seen_at once so the tab's unseen count clears.
const displaySeenAt = ref<string | null | undefined>(undefined);
const lastSentAt = ref<string | null>(null);

const markSeen = useAction((at: string) => inboxActions.markFeedSeen(at), {
  invalidate: [keys.myFeed],
});

watch(
  () => firstPage.value,
  (page) => {
    if (!page) return;
    if (displaySeenAt.value === undefined) displaySeenAt.value = page.seen_at;
    const newest = page.items?.[0]?.created_at;
    if (!newest || page.unseen <= 0) return;
    if (lastSentAt.value && compareIsoNano(newest, lastSentAt.value) <= 0) return;
    lastSentAt.value = newest;
    markSeen.mutate(newest); // Pass raw created_at string untouched so PostgreSQL microseconds are preserved.
  },
  { immediate: true },
);

const unread = (e: FeedEntry) => isFeedUnread(e, displaySeenAt.value);
const hasVisualUnread = computed(() => items.value.some(unread));

function markAllReadNow() {
  const newest = items.value[0]?.created_at;
  if (!newest) return;
  displaySeenAt.value = newest;
  if (!lastSentAt.value || compareIsoNano(newest, lastSentAt.value) > 0) {
    lastSentAt.value = newest;
    markSeen.mutate(newest);
  }
}

const refresh = () => feed.refetch();
</script>

<template>
  <PullToRefresh v-if="props.list" :refresh="refresh" class="flex flex-1 flex-col pb-6">
    <Loading v-if="feed.isLoading.value && items.length === 0" class="py-16" />
    <EmptyState v-else-if="feed.error.value && items.length === 0" class="m-4" :title="$t('读取失败')" :description="errorText(feed.error.value)">
      <template #action><el-button size="small" data-feed-retry @click="feed.refetch()">{{ $t("重试") }}</el-button></template>
    </EmptyState>
    <EmptyState v-else-if="items.length === 0" :title="$t('还没有动态')" :description="$t('里程碑完成、任务交付和观察员提醒会出现在这里。')">
      <template #icon><Inbox /></template>
    </EmptyState>
    <template v-else>
      <div v-if="hasVisualUnread" class="flex justify-end px-5 pb-1">
        <button type="button" class="inline-flex items-center gap-1 text-xs text-muted-foreground hover:text-foreground" data-feed-mark-read @click="markAllReadNow">
          <CheckCheck class="size-3.5" :stroke-width="1.8" />{{ $t("全部标为已读") }}
        </button>
      </div>
      <GroupedList v-for="d in days" :key="d.day" :header="d.day">
        <ListRow
          v-for="e in d.items"
          :key="e.id"
          :to="feedEntryUrl(e) || undefined"
          :static="!feedEntryUrl(e)"
          :title="plainTitleOf(e)"
          :subtitle="feedEntryMeta(e)"
          :inset="68"
          data-activity
        >
          <template #leading>
            <span class="at-icon-tile relative flex size-10 shrink-0 items-center justify-center text-white" :style="{ background: feedKindOf(e.kind).tile }">
              <component :is="feedKindOf(e.kind).icon" class="size-5" />
              <span v-if="unread(e)" class="absolute -right-0.5 -top-0.5 size-2.5 rounded-full bg-info ring-2 ring-panel" data-feed-unread />
            </span>
          </template>
        </ListRow>
      </GroupedList>
      <div v-if="feed.hasNextPage.value" class="flex justify-center pt-3">
        <el-button size="small" :loading="feed.isFetchingNextPage.value" data-feed-more @click="feed.fetchNextPage()">{{ $t("加载更多") }}</el-button>
      </div>
    </template>
  </PullToRefresh>

  <Loading v-else-if="feed.isLoading.value && items.length === 0" class="py-16" />
  <EmptyState v-else-if="feed.error.value && items.length === 0" :title="$t('读取失败')" :description="errorText(feed.error.value)">
    <template #action><el-button size="small" data-feed-retry @click="feed.refetch()">{{ $t("重试") }}</el-button></template>
  </EmptyState>
  <EmptyState v-else-if="items.length === 0" :title="$t('还没有动态')" :description="$t('里程碑完成、任务交付和观察员提醒会出现在这里。')">
    <template #icon><Inbox /></template>
  </EmptyState>
  <div v-else class="flex flex-col gap-5">
    <div v-if="hasVisualUnread" class="-mb-3 flex justify-end">
      <button type="button" class="inline-flex items-center gap-1 rounded-md px-2 py-1 text-xs text-muted-foreground hover:bg-raised hover:text-foreground" data-feed-mark-read @click="markAllReadNow">
        <CheckCheck class="size-3.5" :stroke-width="1.8" />{{ $t("全部标为已读") }}
      </button>
    </div>
    <section v-for="d in days" :key="d.day" class="flex flex-col gap-2">
      <h2 class="text-xs text-muted-foreground">{{ d.day }}</h2>
      <div class="divide-y overflow-hidden rounded-xl border bg-panel">
        <component
          :is="feedEntryUrl(e) ? RouterLink : 'div'"
          v-for="e in d.items"
          :key="e.id"
          v-bind="feedEntryUrl(e) ? { to: feedEntryUrl(e) } : {}"
          :class="['flex items-start gap-3 px-4 py-3', feedEntryUrl(e) && 'hover:bg-raised/50', unread(e) && 'bg-info/[0.04]']"
          data-activity
        >
          <span :class="['mt-0.5 flex size-8 shrink-0 items-center justify-center rounded-full', feedKindOf(e.kind).tone]">
            <component :is="feedKindOf(e.kind).icon" class="size-4" :stroke-width="1.8" />
          </span>
          <span class="min-w-0 flex-1">
            <span class="flex items-center gap-2">
              <span class="min-w-0 truncate text-sm font-medium leading-5">{{ plainTitleOf(e) }}</span>
              <span v-if="unread(e)" class="size-2 shrink-0 rounded-full bg-info" :aria-label="$t('未读')" data-feed-unread />
            </span>
            <span v-if="e.detail" class="block text-[13px] leading-5 text-muted-foreground">{{ plainDetailOf(e) }}</span>
            <span class="block text-xs leading-5 text-muted-foreground">{{ feedEntryMeta(e) }}</span>
          </span>
        </component>
      </div>
    </section>
    <div v-if="feed.hasNextPage.value" class="flex justify-center pt-1">
      <el-button size="small" :loading="feed.isFetchingNextPage.value" data-feed-more @click="feed.fetchNextPage()">{{ $t("加载更多") }}</el-button>
    </div>
  </div>
</template>
