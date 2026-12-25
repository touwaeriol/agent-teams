<script setup lang="ts">
// The 收件箱 tab in the one-column layout (#107 design §2): what waits on the user as a grouped list (等你处理 · n),
// newest first, pull to refresh. A question or approval opens its card in a sheet to answer it right there (with
// 去对话里看); a thread to accept opens its acceptance card the same way. Items drop off once handled. The tab bar carries the count.
import { CircleCheck, MessageCircleQuestion, ShieldCheck } from "lucide-vue-next";
import { computed, ref, type Component } from "vue";
import { RouterLink } from "vue-router";
import ReviewCard from "@/components/app/cards/ReviewCard.vue";
import { conversationOf } from "@/design/work/waiting";
import WaitingCard from "@/components/app/cards/WaitingCard.vue";
import AdaptiveSheet from "@/components/common/AdaptiveSheet.vue";
import GroupedList from "@/components/common/GroupedList.vue";
import ListRow from "@/components/common/ListRow.vue";
import Loading from "@/components/common/Loading.vue";
import PullToRefresh from "@/components/common/PullToRefresh.vue";
import { $t } from "@/i18n";
import type { InboxItem } from "@/lib/inbox";
import { timeAgo } from "@/lib/utils";
import { inboxLabel, inboxLink, inboxThreadNo } from "@/pages/inbox";

const props = defineProps<{ items: InboxItem[]; loading: boolean; refresh: () => Promise<unknown> }>();

const ICON = (i: InboxItem): [Component, string] =>
  i.kind === "review" ? [CircleCheck, "#7A4FD1"] : i.question.kind === "approval" ? [ShieldCheck, "#2F6FDB"] : [MessageCircleQuestion, "#C2570C"];
const title = (i: InboxItem) => (i.kind === "review" ? i.thread.title : i.question.text);
const subtitle = (i: InboxItem) => [inboxLabel(i), i.project.name, inboxThreadNo(i) ? `#${inboxThreadNo(i)}` : null, timeAgo(i.at)].filter(Boolean).join(" · ");

// The open card follows the list: answered elsewhere (or here) it is gone, and so is the sheet.
const openKey = ref<string | null>(null);
const opened = computed(() => props.items.find((i) => i.key === openKey.value) ?? null);
const sheet = computed({ get: () => opened.value !== null, set: (v: boolean) => v || (openKey.value = null) });
const open = (i: InboxItem) => (openKey.value = i.key);
</script>

<template>
  <PullToRefresh :refresh="refresh" class="flex flex-1 flex-col pb-6">
    <Loading v-if="loading && items.length === 0" class="py-16" />
    <GroupedList v-else :footer="$t('所有项目里等你做决定的事，处理完自动消失。')">
      <ListRow v-for="i in items" :key="i.key" :title="title(i)" :subtitle="subtitle(i)" :inset="68" chevron data-testid="inbox-row" @click="open(i)">
        <template #leading>
          <span class="at-icon-tile flex size-10 shrink-0 items-center justify-center text-white" :style="{ background: ICON(i)[1] }"><component :is="ICON(i)[0]" class="size-5" /></span>
        </template>
      </ListRow>
      <ListRow v-if="!items.length" static :title="$t('都处理完了')" :subtitle="$t('有提问、审批或待验收时会出现在这里。')" />
    </GroupedList>
  </PullToRefresh>
  <AdaptiveSheet v-model:open="sheet" :title="opened ? inboxLabel(opened) : ''" :description="opened ? subtitle(opened) : undefined">
    <div v-if="opened" class="flex flex-col gap-3">
      <ReviewCard v-if="opened.kind === 'review'" :thread="opened.thread" variant="mobile" :anchor="opened.key" />
      <WaitingCard v-else :cid="conversationOf(opened.question, [])" :pid="opened.project.id" :question="opened.question" variant="mobile" />
      <RouterLink :to="inboxLink(opened)" class="self-start text-[13px] text-muted-foreground hover:text-foreground" @click="sheet = false">{{ opened.kind === "review" ? "看这个任务" : $t("去对话里看") }}</RouterLink>
    </div>
  </AdaptiveSheet>
</template>
