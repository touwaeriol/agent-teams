<script setup lang="ts">
// Unified project sidebar & mobile push drawer (v5 §3.1):
// 1. Brand header + Inbox badge button + Search toggle button (expandable search input)
// 2. Four main entries: 项目 / 普通会话 / 资料库 / 定时任务
// 3. Three groups: 已置顶 (collapsible) / 项目 / 普通会话 (ordered by visitedAt, archived folded)
// 4. Cross-project 最近讨论串 (up to 10, ThreadMark + #no title + project tag; cached-only search per D4)
// 5. Floating bottom dock: circular user avatar (/me) + "+ 新建会话" pill (/sessions/new)
import { $t } from "@/i18n";
import { useQueryClient } from "@tanstack/vue-query";
import { ChevronDown, ChevronRight, ChevronUp, Clock, CodeXml, FolderKanban, Inbox, LayoutGrid, Plus, Search, X } from "lucide-vue-next";
import { computed, nextTick, onScopeDispose, ref, watch, watchEffect } from "vue";
import { RouterLink, useRoute, useRouter } from "vue-router";
import { HOVER_MS, prefetchThread } from "@/api/prefetch";
import { keys, useProjects } from "@/api/queries";
import type { ThreadView, UserView } from "@/api/views";
import Initial from "@/components/app/Initial.vue";
import SchedulesDialog from "@/components/app/schedules/SchedulesDialog.vue";
import { isSession } from "@/components/app/session/session";
import ThreadMark from "@/components/app/ThreadMark.vue";
import Logo from "@/components/common/Logo.vue";
import { inboxCount } from "@/lib/inbox";
import { matches } from "@/lib/media";
import { readLocal, writeLocal } from "@/lib/persist";
import { forgetThread, recentThreads, visitedAt } from "@/lib/recentNav";
import { threadMark } from "@/lib/threadList";
import { cn } from "@/lib/utils";
import { threadGone } from "./lastBoard";
import { lastProject } from "./lastProject";
import ProjectRow from "./ProjectRow.vue";
import { byVisited, sidebarGroups, sidebarThreads, targetProjectId } from "./projects";
import SideLink from "./SideLink.vue";

const props = defineProps<{ me: UserView }>();
const emit = defineEmits<{ navigate: [] }>();
const route = useRoute();
const router = useRouter();
const qc = useQueryClient();

const pid = computed(() => (typeof route.params.pid === "string" ? route.params.pid : ""));
const activeThreadNo = computed(() => {
  const n = Number(route.params.no);
  return Number.isInteger(n) && n > 0 ? n : null;
});
const projects = useProjects();
const q = ref("");
const searching = ref(false);
const searchInput = ref<HTMLInputElement | null>(null);
const showArchived = ref(false);
const schedulesOpen = ref(false);

const pinnedFoldedKey = computed(() => `at:pinned-projects-folded:${props.me.id}`);
const pinnedFolded = ref(readLocal(pinnedFoldedKey.value) === "1");
watch(pinnedFoldedKey, (k) => (pinnedFolded.value = readLocal(k) === "1"));
function togglePinned() {
  pinnedFolded.value = !pinnedFolded.value;
  writeLocal(pinnedFoldedKey.value, pinnedFolded.value ? "1" : null);
}

// Track QueryCache updates for ["p", pid, "threads"] without triggering any network fetch (D4).
const cacheTick = ref(0);
const unsubscribe = qc.getQueryCache().subscribe((event) => {
  const k = event.query.queryKey;
  if (k[0] === "p" && k[2] === "threads") cacheTick.value++;
});
onScopeDispose(unsubscribe);

const threadsOf = (id: string) => {
  void cacheTick.value;
  return qc.getQueryData<ThreadView[]>(keys.threads(id));
};

const hasQuery = computed(() => q.value.trim().length > 0);
const pinnedHidden = computed(() => pinnedFolded.value && !hasQuery.value);
const visited = computed(() => visitedAt(props.me.id));
const view = computed(() => sidebarGroups(projects.data.value ?? [], q.value, visited.value));
const current = computed(() => (projects.data.value ?? []).find((p) => p.id === pid.value));
const waitingCount = computed(() => inboxCount(projects.data.value ?? []));
const userName = computed(() => props.me.display_name || props.me.email.split("@")[0] || "?");

const targetPid = computed(() => targetProjectId(projects.data.value ?? [], pid.value, lastProject.value, visited.value));
const sessionEntryTo = computed(() => {
  const liveSessions = (projects.data.value ?? []).filter((p) => !p.archived && isSession(p)).sort(byVisited(visited.value));
  return liveSessions[0] ? `/sessions/${liveSessions[0].id}` : "/sessions/new";
});

const recentItems = computed(() =>
  sidebarThreads({
    projects: projects.data.value,
    q: q.value,
    recents: recentThreads(props.me.id),
    visited: visited.value,
    fallbackPid: current.value && !isSession(current.value) ? current.value.id : "",
    threadsOf,
  }),
);

// Prune stored recent threads once cache confirms the project or thread was deleted/archived.
watchEffect(() => {
  const list = projects.data.value;
  const byId = list ? new Map(list.map((p) => [p.id, p])) : null;
  for (const r of recentThreads(props.me.id)) {
    if (byId && !byId.has(r.pid)) {
      forgetThread(props.me.id, r.pid, r.no);
      continue;
    }
    const cached = threadsOf(r.pid);
    if (cached && threadGone(cached, r.no)) forgetThread(props.me.id, r.pid, r.no);
  }
});

let hoverTimer: ReturnType<typeof setTimeout> | undefined;
const onThreadLeave = () => clearTimeout(hoverTimer);
function onThreadEnter(e: PointerEvent, tid: string) {
  if (e.pointerType !== "mouse") return;
  onThreadLeave();
  hoverTimer = setTimeout(() => void prefetchThread(qc, tid), HOVER_MS);
}
onScopeDispose(onThreadLeave);

const nav = () => emit("navigate");

function toggleSearch() {
  searching.value = !searching.value;
  if (!searching.value) {
    q.value = "";
    return;
  }
  void nextTick(() => searchInput.value?.focus());
}

function closeSearch() {
  q.value = "";
  searching.value = false;
}

function openSchedules() {
  nav();
  if (!targetPid.value) {
    void router.push("/projects");
    return;
  }
  if (matches("(min-width: 1024px)")) {
    schedulesOpen.value = true;
    return;
  }
  void router.push({ path: `/projects/${targetPid.value}`, query: { sheet: "schedules" } });
}
</script>

<template>
  <nav :aria-label="$t('项目')" class="relative flex h-full w-[min(312px,82vw)] max-w-full shrink-0 flex-col border-r bg-sidebar md:w-[256px]">
    <div class="flex h-14 shrink-0 items-center justify-between gap-2 pl-[18px] pr-3">
      <RouterLink
        :to="current && !isSession(current) ? `/projects/${current.id}/overview` : '/'"
        class="flex min-w-0 items-center gap-2.5 text-[16px] font-semibold tracking-tight"
        @click="nav"
      >
        <Logo class="size-5 shrink-0" />
        <span class="truncate">Agent Teams</span>
      </RouterLink>
      <div class="flex shrink-0 items-center gap-2">
        <RouterLink
          to="/inbox"
          :aria-label="$t('待处理')"
          :title="$t('待处理')"
          class="relative flex size-9 items-center justify-center rounded-full border bg-panel text-foreground shadow-[0_1px_2px_rgba(0,0,0,0.04)] transition-colors hover:bg-raised"
          @click="nav"
        >
          <Inbox class="size-4" :stroke-width="1.8" />
          <span
            v-if="waitingCount > 0"
            data-testid="sidebar-inbox-badge"
            class="absolute -right-1 -top-1 flex h-[17px] min-w-[17px] items-center justify-center rounded-full border-2 border-sidebar bg-[#C2570C] px-1 text-[10.5px] font-bold text-white"
          >
            {{ waitingCount }}
          </span>
        </RouterLink>
        <button
          type="button"
          :aria-label="$t('搜索')"
          :title="$t('搜索')"
          :aria-expanded="searching"
          :class="cn('flex size-9 items-center justify-center rounded-full border shadow-[0_1px_2px_rgba(0,0,0,0.04)] transition-colors', searching ? 'border-input bg-accent text-foreground' : 'bg-panel text-foreground hover:bg-raised')"
          @click="toggleSearch"
        >
          <Search class="size-4" :stroke-width="1.8" />
        </button>
      </div>
    </div>

    <div v-if="searching" class="mx-3 mb-1.5 flex h-9 shrink-0 items-center gap-2 rounded-xl border bg-panel px-2.5">
      <Search class="size-4 shrink-0 text-muted-foreground" :stroke-width="1.8" />
      <input
        ref="searchInput"
        v-model="q"
        :placeholder="$t('搜索项目、会话或 #讨论串')"
        class="min-w-0 flex-1 bg-transparent text-[13px] text-foreground outline-none placeholder:text-muted-foreground"
        @keydown.esc="closeSearch"
      />
      <button
        type="button"
        :aria-label="$t('关闭')"
        class="flex size-5 shrink-0 items-center justify-center rounded text-muted-foreground hover:text-foreground"
        @click="closeSearch"
      >
        <X class="size-3.5" :stroke-width="2" />
      </button>
    </div>

    <div class="scroll-thin flex-1 overflow-y-auto px-3 pb-20 pt-1">
      <div v-if="!hasQuery" class="flex flex-col gap-0.5">
        <div class="group relative">
          <SideLink to="/projects" @navigate="nav">
            <template #icon><FolderKanban /></template>
            {{ $t("项目") }}
          </SideLink>
          <RouterLink
            to="/projects/new"
            :aria-label="$t('新建项目')"
            :title="$t('新建项目')"
            class="absolute right-1.5 top-1/2 hidden -translate-y-1/2 rounded-md p-1 text-muted-foreground hover:bg-accent hover:text-foreground focus-visible:flex group-hover:flex"
            @click="nav"
          >
            <Plus class="size-4" />
          </RouterLink>
        </div>
        <SideLink :to="sessionEntryTo" @navigate="nav">
          <template #icon><CodeXml /></template>
          {{ $t("普通会话") }}
        </SideLink>
        <SideLink :to="targetPid ? `/projects/${targetPid}/deliverables` : '/projects'" @navigate="nav">
          <template #icon><LayoutGrid /></template>
          {{ $t("资料库") }}
        </SideLink>
        <button
          type="button"
          class="flex h-9 w-full items-center gap-2.5 rounded-lg px-2.5 text-left hover:bg-accent/60 [&_svg]:size-4"
          @click="openSchedules"
        >
          <Clock :stroke-width="1.8" />
          {{ $t("定时任务") }}
        </button>
      </div>

      <div v-for="g in view.groups" :key="g.id" class="mt-3.5">
        <button
          v-if="g.id === 'pinned'"
          type="button"
          :aria-expanded="!pinnedHidden"
          class="flex w-full items-center justify-between px-2.5 pb-1.5 text-xs text-muted-foreground hover:text-foreground"
          @click="togglePinned"
        >
          <span>{{ g.title }}</span>
          <ChevronDown v-if="pinnedHidden" class="size-3.5" :stroke-width="2" />
          <ChevronUp v-else class="size-3.5" :stroke-width="2" />
        </button>
        <span v-else class="block px-2.5 pb-1.5 text-xs text-muted-foreground">{{ g.title }}</span>
        <div v-if="g.id !== 'pinned' || !pinnedHidden" class="flex flex-col gap-px">
          <ProjectRow v-for="p in g.items" :key="p.id" :project="p" :current="p.id === pid" @navigate="nav" />
        </div>
      </div>

      <div v-if="view.archived.length > 0" class="mt-3.5">
        <button
          type="button"
          class="flex items-center gap-1.5 px-2.5 text-xs text-muted-foreground hover:text-foreground"
          @click="showArchived = !showArchived"
        >
          {{ $t("已归档 {n}", { n: view.archived.length }) }}
          <ChevronRight :class="cn('size-2.5 transition-transform', showArchived && 'rotate-90')" :stroke-width="2" />
        </button>
        <div v-if="showArchived" class="mt-1.5 flex flex-col gap-px opacity-80">
          <ProjectRow v-for="p in view.archived" :key="p.id" :project="p" :current="p.id === pid" @navigate="nav" />
        </div>
      </div>

      <div v-if="recentItems.length > 0" class="mt-3.5" data-testid="sidebar-recent-threads">
        <span class="block px-2.5 pb-1.5 text-xs text-muted-foreground">{{ hasQuery ? $t("讨论串") : $t("最近讨论串") }}</span>
        <div class="flex flex-col gap-px">
          <RouterLink
            v-for="item in recentItems"
            :key="`${item.pid}:${item.no}`"
            :to="`/projects/${item.pid}/threads/${item.no}`"
            :aria-current="pid === item.pid && activeThreadNo === item.no ? 'page' : undefined"
            :class="cn('flex h-9 items-center gap-2 rounded-lg px-2.5 text-[13.5px]', pid === item.pid && activeThreadNo === item.no ? 'bg-accent font-semibold' : 'hover:bg-accent/60')"
            @pointerenter="(e) => item.thread && onThreadEnter(e, item.thread.id)"
            @pointerleave="onThreadLeave"
            @click="nav"
          >
            <ThreadMark v-if="item.thread" :thread="item.thread" :mark="threadMark(item.thread)" class="!mt-0" />
            <span v-else class="size-2 shrink-0 rounded-full bg-muted-foreground/50" aria-hidden="true" />
            <span class="min-w-0 flex-1 truncate">{{ item.thread?.title ? `#${item.no} ${item.thread.title}` : `#${item.no}` }}</span>
            <span v-if="item.projectName" class="max-w-[74px] shrink-0 truncate rounded bg-foreground/[0.06] px-1.5 py-0.5 text-[11px] font-normal text-muted-foreground">
              {{ item.projectName }}
            </span>
          </RouterLink>
        </div>
      </div>

      <p v-if="projects.data.value && view.shown.length === 0 && recentItems.length === 0" class="mt-3.5 px-2.5 text-xs text-muted-foreground">
        {{ hasQuery ? $t("没有匹配的项目或会话") : $t("还没有项目或会话") }}
      </p>
    </div>

    <div class="pointer-events-none absolute inset-x-0 bottom-0 flex h-[72px] items-end justify-between bg-gradient-to-t from-sidebar from-60% to-transparent px-3.5 pb-3.5">
      <RouterLink
        to="/me"
        :aria-label="$t('我的')"
        :title="`${userName} · ${$t('我的')}`"
        class="pointer-events-auto flex size-10 items-center justify-center rounded-full border-2 border-panel shadow-[0_2px_8px_rgba(0,0,0,0.1)] transition-transform active:scale-95"
        @click="nav"
      >
        <Initial :name="userName" bg="#F4E3D7" fg="#A24E1E" :size="36" round />
      </RouterLink>
      <RouterLink
        to="/sessions/new"
        class="pointer-events-auto inline-flex h-10 items-center gap-1.5 rounded-full bg-primary px-4 text-[13.5px] font-semibold text-primary-foreground shadow-[0_4px_14px_rgba(0,0,0,0.16)] transition-opacity hover:opacity-90 active:scale-[0.98]"
        @click="nav"
      >
        <Plus class="size-4" :stroke-width="2.2" />
        {{ $t("新建会话") }}
      </RouterLink>
    </div>

    <SchedulesDialog v-if="targetPid" v-model:open="schedulesOpen" :pid="targetPid" />
  </nav>
</template>
