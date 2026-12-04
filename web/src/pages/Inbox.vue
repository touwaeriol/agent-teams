<script setup lang="ts">
// /inbox (待处理): every question, approval and acceptance waiting on the user, across projects,
// answered right here with the same cards as the chats. Done items drop off by themselves. In the one-column layout
// it is the 收件箱 tab (#107): NavBar's large title over InboxList (a grouped list; a row opens its card in a sheet).
import { $t } from "@/i18n";
import { Inbox } from "lucide-vue-next";
import { computed } from "vue";
import { RouterLink } from "vue-router";
import { useProjects, useWaitingFor } from "@/api/queries";
import WaitingCard from "@/components/app/cards/WaitingCard.vue";
import EmptyState from "@/components/common/EmptyState.vue";
import Loading from "@/components/common/Loading.vue";
import NavBar from "@/components/shell/NavBar.vue";
import NavButton from "@/components/shell/NavButton.vue";
import { inboxItems, projectsWaiting } from "@/lib/inbox";
import { timeAgo } from "@/lib/utils";
import { useQueryClient } from "@tanstack/vue-query";
import InboxList from "@/components/app/inbox/InboxList.vue";
import { useNavMode } from "@/components/shell/nav";
import { inboxLabel, inboxLink, inboxThreadNo, inboxTone } from "./inbox";

const projects = useProjects();
const waitingProjects = computed(() => projectsWaiting(projects.data.value ?? []));
const waiting = useWaitingFor(() => waitingProjects.value.map((p) => p.id));
const items = computed(() => inboxItems(waitingProjects.value.map((project, i) => ({ project, waiting: waiting.value[i]?.data ?? undefined }))));
const loading = computed(() => projects.isLoading.value || waiting.value.some((q) => q.isLoading));

const LABEL = inboxLabel;
const TONE = inboxTone;
const no = inboxThreadNo;
const link = inboxLink;
const mode = useNavMode();
const qc = useQueryClient();
/** Pull to refresh: the project list (counts) and every project's waiting items. */
const refresh = () => qc.refetchQueries({ predicate: (q) => q.queryKey[0] === "projects" || q.queryKey.at(-1) === "waiting" });
</script>

<template>
  <div v-if="!mode.list" class="flex min-h-full flex-col [&>*]:shrink-0">
    <NavBar :title="$t('收件箱')" large />
    <InboxList :items="items" :loading="loading" :refresh="refresh" class="flex-1" />
  </div>
  <main v-else class="px-4 pb-24 pt-4 sm:px-8 sm:pt-10">
    <div class="mx-auto flex max-w-[720px] flex-col gap-3">
      <div class="flex items-center gap-2">
        <NavButton />
        <h1 class="flex-1 text-2xl font-semibold">{{ $t("待处理") }}</h1>
      </div>
      <p class="-mt-1 text-[13px] text-muted-foreground">{{ $t("所有项目里等你做决定的事，处理完自动消失。") }}</p>
      <Loading v-if="loading && items.length === 0" class="py-16" />
      <EmptyState v-else-if="items.length === 0" :title="$t('没有等你处理的事')" :description="$t('有提问、审批或待验收时会出现在这里。')">
        <template #icon><Inbox /></template>
      </EmptyState>
      <section v-for="i in items" :key="i.key" class="flex flex-col gap-2.5 rounded-2xl border bg-panel p-3.5">
        <div class="flex items-center justify-between gap-2 text-xs text-muted-foreground">
          <span class="truncate">
            <b :class="TONE(i)">{{ LABEL(i) }}</b> · {{ i.project.name }}<template v-if="no(i)"> · #{{ no(i) }}</template>
          </span>
          <span class="shrink-0">{{ timeAgo(i.at) }}</span>
        </div>
        <WaitingCard v-if="i.kind === 'question'" :cid="i.question.conversation_id" :pid="i.project.id" :question="i.question" variant="mobile" />
        <div v-else class="flex items-center gap-3">
          <span class="min-w-0 flex-1 text-sm leading-[21px]">{{ i.thread.title }}</span>
          <RouterLink :to="link(i)" class="shrink-0 rounded-full bg-[#E3EFE7] px-3.5 py-1.5 text-sm font-semibold text-[#2E7D4F]">{{ $t("查看") }}</RouterLink>
        </div>
        <RouterLink v-if="i.kind === 'question'" :to="link(i)" class="self-start text-xs text-muted-foreground hover:text-foreground">{{ $t("去对话里看") }}</RouterLink>
      </section>
    </div>
  </main>
</template>
