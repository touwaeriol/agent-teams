<script setup lang="ts">
// /inbox (收件箱), two tabs (?tab=activity): 等你处理 — every question, approval and acceptance waiting on the user, across
// projects, handled right here with the same cards as the chats, done items drop off by themselves; 动态 — what finished,
// what the observer noticed, failures the coordinator already handles. In the one-column layout it is the 收件箱 tab
// (#107): NavBar's large title over InboxList (a grouped list; a row opens its card in a sheet).
import { $t } from "@/i18n";
import { Inbox } from "lucide-vue-next";
import { computed } from "vue";
import { RouterLink, useRoute, useRouter } from "vue-router";
import ReviewCard from "@/components/app/cards/ReviewCard.vue";
import WaitingCard from "@/components/app/cards/WaitingCard.vue";
import EnableNotificationsButton from "@/components/app/notifications/EnableNotificationsButton.vue";
import ActivityFeed from "@/design/work/ActivityFeed.vue";
import { conversationOf, provideAnswered } from "@/design/work/waiting";
import { useMergeWatch } from "@/design/work/useMergeWatch";
import SegmentedTabs from "@/components/common/SegmentedTabs.vue";
import EmptyState from "@/components/common/EmptyState.vue";
import Loading from "@/components/common/Loading.vue";
import NavButton from "@/components/shell/NavButton.vue";
import ScrollPage from "@/components/shell/ScrollPage.vue";
import { useInbox } from "@/components/app/inbox/useInbox";
import { timeAgo } from "@/lib/utils";
import { useQueryClient } from "@tanstack/vue-query";
import InboxList from "@/components/app/inbox/InboxList.vue";
import { useNavMode } from "@/components/shell/nav";
import { ROUND_BUTTON } from "@/components/shell/shell";
import { inboxLabel, inboxLink, inboxSource, inboxTone } from "./inbox";

const { items, loading } = useInbox();

type InboxTab = "todo" | "activity";
const route = useRoute();
const router = useRouter();
const tab = computed<InboxTab>({
  get: () => (route.query.tab === "activity" ? "activity" : "todo"),
  set: (t) => void router.replace({ query: t === "todo" ? {} : { tab: t } }),
});
const tabs = computed<{ id: InboxTab; label: string }[]>(() => [
  { id: "todo", label: items.value.length ? `等你处理 ${items.value.length}` : "等你处理" },
  { id: "activity", label: "动态" },
]);
provideAnswered();
useMergeWatch(() => items.value);
const mode = useNavMode();
const qc = useQueryClient();
/** Pull to refresh: the project list (counts) and every project's waiting items. */
const refresh = () => qc.refetchQueries({ predicate: (q) => q.queryKey[0] === "projects" || q.queryKey.at(-1) === "waiting" });
</script>

<template>
  <ScrollPage :title="$t('收件箱')" large>
    <template v-if="!mode.list" #right><EnableNotificationsButton :class="ROUND_BUTTON" /></template>
    <template v-if="!mode.list">
      <div class="shrink-0 px-4 pb-4 pt-1"><SegmentedTabs v-model="tab" :items="tabs" aria-label="收件箱" /></div>
      <InboxList v-if="tab === 'todo'" :items="items" :loading="loading" :refresh="refresh" />
      <ActivityFeed v-else list />
    </template>
    <main v-else class="px-4 pb-24 pt-4 sm:px-8 sm:pt-10">
      <div class="mx-auto flex max-w-[720px] flex-col gap-3">
        <div class="flex items-center gap-2">
          <NavButton />
          <h1 class="flex-1 text-2xl font-semibold">{{ $t("收件箱") }}</h1>
          <EnableNotificationsButton />
        </div>
        <div class="flex pb-1"><SegmentedTabs v-model="tab" :items="tabs" aria-label="收件箱" /></div>
        <ActivityFeed v-if="tab === 'activity'" />
        <template v-else>
        <Loading v-if="loading && items.length === 0" class="py-16" />
        <EmptyState v-else-if="items.length === 0" :title="$t('没有等你处理的事')" :description="$t('有提问、审批或待验收时会出现在这里。')">
          <template #icon><Inbox /></template>
        </EmptyState>
        <section v-for="i in items" :key="i.key" class="flex flex-col gap-1.5 pb-3">
          <div class="flex items-center gap-2 px-1 text-xs text-muted-foreground">
            <span class="min-w-0 flex-1 truncate"><b :class="inboxTone(i)">{{ inboxLabel(i) }}</b> · {{ inboxSource(i) }} · {{ timeAgo(i.at) }}</span>
            <RouterLink :to="inboxLink(i)" class="shrink-0 hover:text-foreground">{{ i.kind === "question" ? $t("去对话里看") : "看这个任务" }}</RouterLink>
          </div>
          <WaitingCard v-if="i.kind === 'question'" :cid="conversationOf(i.question, [])" :pid="i.project.id" :question="i.question" />
          <ReviewCard v-else :thread="i.thread" :anchor="i.key" />
        </section>
        </template>
      </div>
    </main>
  </ScrollPage>
</template>
