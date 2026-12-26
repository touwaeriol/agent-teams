<script setup lang="ts">
// /inbox (收件箱), two tabs (/inbox and /inbox?tab=activity):
// - 等你处理 (`GET /api/me/waiting`): questions, approvals and acceptances handled inline via shared WaitingCards / InboxList, other kinds with direct buttons;
// - 动态 (`GET /api/me/feed`): paginated cross-project activity feed with unread state and `POST /api/me/feed/seen`.
import { useQueryClient } from "@tanstack/vue-query";
import { Inbox } from "lucide-vue-next";
import { computed } from "vue";
import { useRoute, useRouter } from "vue-router";
import { errorText } from "@/api/mutations";
import { useMyFeed } from "@/api/queries";
import WaitingCards from "@/components/app/cards/WaitingCards.vue";
import ActivityFeed from "@/components/app/inbox/ActivityFeed.vue";
import InboxList from "@/components/app/inbox/InboxList.vue";
import { useInbox } from "@/components/app/inbox/useInbox";
import { useMergeWatch } from "@/components/app/inbox/useMergeWatch";
import EnableNotificationsButton from "@/components/app/notifications/EnableNotificationsButton.vue";
import EmptyState from "@/components/common/EmptyState.vue";
import Loading from "@/components/common/Loading.vue";
import SegmentedTabs from "@/components/common/SegmentedTabs.vue";
import NavButton from "@/components/shell/NavButton.vue";
import { useNavMode } from "@/components/shell/nav";
import ScrollPage from "@/components/shell/ScrollPage.vue";
import { ROUND_BUTTON } from "@/components/shell/shell";
import { $t } from "@/i18n";
import { inboxTabOf, inboxTabs, type InboxTab } from "./inbox";

const { items, loading, error, retry } = useInbox();
const feed = useMyFeed();
const unseenFeed = computed(() => feed.data.value?.pages[0]?.unseen ?? 0);

const route = useRoute();
const router = useRouter();
const tab = computed<InboxTab>({
  get: () => inboxTabOf(route.query.tab),
  set: (t) => void router.replace({ query: t === "todo" ? {} : { tab: t } }),
});
const tabs = computed(() => inboxTabs(items.value.length, unseenFeed.value));

useMergeWatch(() => items.value);
const mode = useNavMode();
const qc = useQueryClient();
const refresh = () =>
  qc.refetchQueries({
    predicate: (q) => q.queryKey[0] === "projects" || q.queryKey.at(-1) === "waiting" || q.queryKey.at(-1) === "feed",
  });
</script>

<template>
  <ScrollPage :title="$t('收件箱')" large>
    <template v-if="!mode.list" #right><EnableNotificationsButton :class="ROUND_BUTTON" /></template>
    <template v-if="!mode.list">
      <div class="shrink-0 px-4 pb-4 pt-1"><SegmentedTabs v-model="tab" :items="tabs" :aria-label="$t('收件箱')" /></div>
      <InboxList v-if="tab === 'todo'" :items="items" :loading="loading" :error="error" :retry="retry" :refresh="refresh" />
      <ActivityFeed v-else list />
    </template>
    <main v-else class="px-4 pb-24 pt-4 sm:px-8 sm:pt-10">
      <div class="mx-auto flex max-w-[720px] flex-col gap-3">
        <div class="flex items-center gap-2">
          <NavButton />
          <h1 class="flex-1 text-2xl font-semibold">{{ $t("收件箱") }}</h1>
          <EnableNotificationsButton />
        </div>
        <div class="flex pb-1"><SegmentedTabs v-model="tab" :items="tabs" :aria-label="$t('收件箱')" /></div>
        <ActivityFeed v-if="tab === 'activity'" />
        <template v-else>
          <Loading v-if="loading && items.length === 0" class="py-16" />
          <EmptyState v-else-if="error && items.length === 0" :title="$t('读取失败')" :description="errorText(error)">
            <template #action><el-button size="small" data-inbox-retry @click="retry()">{{ $t("重试") }}</el-button></template>
          </EmptyState>
          <EmptyState v-else-if="items.length === 0" :title="$t('没有等你处理的事')" :description="$t('有提问、审批或待验收时会出现在这里。')">
            <template #icon><Inbox /></template>
          </EmptyState>
          <WaitingCards v-else :items="items" show-project :heading="false" />
        </template>
      </div>
    </main>
  </ScrollPage>
</template>
