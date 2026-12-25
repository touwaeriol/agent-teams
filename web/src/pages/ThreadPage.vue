<script setup lang="ts">
// A thread on its own page: the same chat-only view as the right panel (header, conversation
// with you and the lead, message box), at reading width. Phones and narrow screens get it for
// /projects/:pid/threads/:no (kept alive across recent threads); wide screens open the panel
// there and this page at /full.
import { $t } from "@/i18n";
import { computed, onActivated, onDeactivated, ref, watch } from "vue";
import { RouterLink, useRoute, useRouter } from "vue-router";
import { useMe, useThreadByNo, useThreads, useWaiting } from "@/api/queries";
import ThreadDetail from "@/components/app/thread/ThreadDetail.vue";
import { detailViewOf, threadNav } from "@/components/app/thread/detail";
import type { ThreadViewId } from "@/components/app/threadMenu";
import EmptyState from "@/components/common/EmptyState.vue";
import Loading from "@/components/common/Loading.vue";
import NavBar from "@/components/shell/NavBar.vue";
import { provideActive } from "@/lib/active";
import { goBackIf } from "@/lib/back";
import { useIsWide } from "@/lib/media";
import { flushDrafts } from "@/lib/persist";
import { useReminderAlerts } from "@/lib/reminders";
import { listOrder, loadFolded } from "@/lib/threadList";
import { listFilterOf, listView } from "@/lib/threadListView";
import { threadPath, waitingIndex } from "./main/logic";

const props = defineProps<{ pid?: string; no?: number }>();
const route = useRoute();
const router = useRouter();
const active = ref(true);
provideActive(active);
// Prefer explicit props (ThreadRoute KeepAlive); for standalone routes (/full) freeze the last value while deactivated.
const pid = computed<string>((prev) => props.pid ?? (active.value ? String(route.params.pid ?? "") : (prev ?? "")));
const no = computed<number>((prev) => props.no ?? (active.value ? Number(route.params.no) : (prev ?? NaN)));
const full = computed<boolean>((prev) => (active.value ? route.path.endsWith("/full") : Boolean(prev)));
const view = ref<ThreadViewId | null>(detailViewOf(route.params.tab));
watch(
  [() => route.params.tab, active] as const,
  ([tab, on]) => {
    if (on && Number(route.params.no) === no.value) view.value = detailViewOf(tab);
  },
);
onActivated(() => (active.value = true));
onDeactivated(() => {
  active.value = false;
  flushDrafts();
});

const { thread, isLoading } = useThreadByNo(pid, no);
const wide = useIsWide();
const home = () => void router.push(`/projects/${pid.value}`);
/** ‹ goes back only when the previous entry is this project's board/list or its 首页, else replaces with the thread list. */
const toList = () =>
  goBackIf(
    router,
    wide.value ? `/projects/${pid.value}` : `/projects/${pid.value}?sheet=threads`,
    (back) => [`/projects/${pid.value}`, `/projects/${pid.value}/overview`].includes(back.path),
  );
const threads = useThreads(pid);
const waiting = useWaiting(pid);
const me = useMe();
/** 上一个 / 下一个讨论串 in the panel list's order, staying on this page (full or not). */
const nav = computed(() => {
  const order = listOrder(threads.data.value ?? [], no.value, listFilterOf(listView(pid.value)), waitingIndex(waiting.data.value?.questions), loadFolded(me.data.value?.id ?? "anon"));
  return threadNav(order, no.value, (n) => `${threadPath(pid.value, n)}${full.value ? "/full" : ""}`);
});
useReminderAlerts(() => threads.data.value ?? [], (n) => void router.push(threadPath(pid.value, n)), () => active.value);
const expand = computed(() => (wide.value && thread.value ? { to: threadPath(pid.value, thread.value.no), label: $t("退出全屏"), collapse: true } : undefined));
</script>

<template>
  <div v-if="isLoading || !thread" class="flex h-full min-h-0 flex-col overflow-hidden">
    <NavBar />
    <Loading v-if="isLoading" class="min-h-0 flex-1" />
    <EmptyState v-else :title="$t('找不到讨论串 #{no}', { no })" :description="$t('它可能已被归档或删除。')">
      <template #action>
        <RouterLink v-slot="{ href, navigate }" :to="`/projects/${pid}`" custom>
          <el-button tag="a" :href="href" type="primary" @click="navigate">{{ $t("回到项目") }}</el-button>
        </RouterLink>
      </template>
    </EmptyState>
  </div>
  <div v-else class="flex h-full min-h-0 flex-col overflow-hidden bg-panel">
    <ThreadDetail :key="thread.id" :pid="pid" :thread="thread" :view="active ? view : null" :expand="expand" :nav="nav" layout="page" :closable="wide" @view="(v) => (view = v)" @back="toList" @close="home" />
  </div>
</template>
