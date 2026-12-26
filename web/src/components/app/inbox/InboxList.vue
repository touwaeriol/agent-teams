<script setup lang="ts">
// Mobile one-column Inbox "等你处理" list: every WaitingItem across projects with its kind tile.
// Inline items (question, approval, acceptance) open in an AdaptiveSheet so the user can answer or accept/reject in place;
// non-inline items navigate directly to their target page.
import { computed, ref } from "vue";
import { RouterLink, useRouter } from "vue-router";
import { errorText } from "@/api/mutations";
import type { WaitingItem } from "@/api/views";
import { provideAnswered, waitingItemUrl, waitingKindOf, waitingTitle } from "@/components/app/cards/waiting";
import WaitingItemBody from "@/components/app/cards/WaitingItemBody.vue";
import AdaptiveSheet from "@/components/common/AdaptiveSheet.vue";
import EmptyState from "@/components/common/EmptyState.vue";
import GroupedList from "@/components/common/GroupedList.vue";
import ListRow from "@/components/common/ListRow.vue";
import Loading from "@/components/common/Loading.vue";
import PullToRefresh from "@/components/common/PullToRefresh.vue";
import { $t } from "@/i18n";
import { inboxRowLabel, inboxRowSubtitle } from "@/pages/inbox";

const props = defineProps<{ items: WaitingItem[]; loading: boolean; error?: unknown; retry?: () => unknown; refresh: () => Promise<unknown> }>();
const router = useRouter();
provideAnswered();

const spec = (i: WaitingItem) => waitingKindOf(i.kind);

const openId = ref<string | null>(null);
const opened = computed(() => props.items.find((i) => i.id === openId.value && spec(i).inline) ?? null);
const sheet = computed({ get: () => opened.value !== null, set: (v: boolean) => v || (openId.value = null) });

function open(i: WaitingItem) {
  if (spec(i).inline) openId.value = i.id;
  else void router.push(waitingItemUrl(i));
}
</script>

<template>
  <PullToRefresh :refresh="refresh" class="flex flex-1 flex-col pb-6">
    <Loading v-if="loading && items.length === 0" class="py-16" />
    <EmptyState v-else-if="error && items.length === 0" class="m-4" :title="$t('读取失败')" :description="errorText(error)">
      <template #action><el-button size="small" data-inbox-retry @click="retry ? retry() : refresh()">{{ $t("重试") }}</el-button></template>
    </EmptyState>
    <GroupedList v-else :footer="$t('所有项目里等你做决定的事，处理完自动消失。')">
      <ListRow
        v-for="i in items"
        :key="i.id"
        :title="waitingTitle(i)"
        :subtitle="inboxRowSubtitle(i)"
        :inset="68"
        chevron
        data-testid="inbox-row"
        @click="open(i)"
      >
        <template #leading>
          <span class="at-icon-tile flex size-10 shrink-0 items-center justify-center text-white" :style="{ background: spec(i).tile }">
            <component :is="spec(i).icon" class="size-5" />
          </span>
        </template>
      </ListRow>
      <ListRow v-if="!items.length" static :title="$t('都处理完了')" :subtitle="$t('有提问、审批或待验收时会出现在这里。')" />
    </GroupedList>
  </PullToRefresh>
  <AdaptiveSheet v-model:open="sheet" :title="opened ? inboxRowLabel(opened) : ''" :description="opened ? inboxRowSubtitle(opened) : undefined">
    <div v-if="opened" class="flex flex-col gap-3">
      <WaitingItemBody :item="opened" variant="mobile" :anchor="opened.id" />
      <RouterLink :to="waitingItemUrl(opened)" class="self-start text-[13px] text-muted-foreground hover:text-foreground" @click="sheet = false">
        {{ opened.thread_no === null ? $t("去对话里看") : spec(opened).actionLabel }}
      </RouterLink>
    </div>
  </AdaptiveSheet>
</template>
