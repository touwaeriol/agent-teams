<script setup lang="ts">
// Unified project sidebar & mobile push drawer (v5 §3.1 & §3.3):
// 1. Brand header + Inbox badge button + Search toggle button (expandable search input)
// 2. Four main entries: 项目 (also clears the filter) / 普通会话 (filter toggle: hides
//    unpinned projects and 最近任务, never 已置顶) / 资料库 / 定时任务
// 3. Three groups: 已置顶 (collapsible) / 项目 / 普通会话 in the stable project order, archived folded;
//    rows are dragged within their group to reorder (not while searching), saved to the server
// 4. Cross-project 最近任务 (up to 10, ThreadMark + #no title + project tag; cached-only search per D4)
// 5. SidebarFooter: mobile floating avatar + "+ 新建会话"; desktop adds node status + settings gear
import { $t } from "@/i18n";
import { useQueryClient, type QueryClient } from "@tanstack/vue-query";
import { ChevronDown, ChevronRight, ChevronUp, Clock, CodeXml, FolderKanban, Inbox, LayoutGrid, Plus, Search, X } from "lucide-vue-next";
import { computed, nextTick, onScopeDispose, ref, watch, watchEffect } from "vue";
import { RouterLink, useRoute, useRouter } from "vue-router";
import { HOVER_MS, prefetchThread } from "@/api/prefetch";
import { keys, useProjects } from "@/api/queries";
import type { ProjectView, ThreadView, UserView } from "@/api/views";
import SchedulesDialog from "@/components/app/schedules/SchedulesDialog.vue";
import { isSession } from "@/components/app/session/session";
import ThreadMark from "@/components/app/ThreadMark.vue";
import Logo from "@/components/common/Logo.vue";
import { useInboxCount } from "./nav";
import { isRestored } from "@/lib/liveCache";
import { matches } from "@/lib/media";
import { readLocal, writeLocal } from "@/lib/persist";
import { recentThreads, visitedAt } from "@/lib/recentNav";
import { threadMark } from "@/lib/threadList";
import { useDragSort } from "@/lib/dragSort";
import { cn } from "@/lib/utils";
import { forgetThread } from "@/stores/projectUi";
import { lastProject } from "./lastProject";
import { saveProjectOrder } from "./projectOrder";
import ProjectRow from "./ProjectRow.vue";
import { sidebarGroups, sidebarThreads, targetProjectId, threadGone } from "./projects";
import SidebarFooter from "./SidebarFooter.vue";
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
const sessionsOnly = ref(false);
const searchInput = ref<HTMLInputElement | null>(null);
const showArchived = ref(false);
const schedulesOpen = ref(false);

const pinnedFoldedKey = computed(() => `at:pinned-projects-folded:${props.me.id}`);
const pinnedFolded = ref(readLocal(pinnedFoldedKey.value) === "1");
watch(
  () => props.me.id,
  (id) => {
    pinnedFolded.value = readLocal(`at:pinned-projects-folded:${id}`) === "1";
    sessionsOnly.value = false;
  },
);
function togglePinned() {
  pinnedFolded.value = !pinnedFolded.value;
  writeLocal(pinnedFoldedKey.value, pinnedFolded.value ? "1" : null);
}

// Track QueryCache updates for projects and ["p", pid, "threads"] without triggering any network fetch (D4).
const cacheTick = ref(0);
const unsubscribe = qc.getQueryCache().subscribe((event) => {
  const k = event.query.queryKey;
  if (k[0] === "projects" || (k[0] === "p" && k[2] === "threads")) cacheTick.value++;
});
onScopeDispose(unsubscribe);

const threadsOf = (id: string) => {
  void cacheTick.value;
  return qc.getQueryData<ThreadView[]>(keys.threads(id));
};

/** Returns cached data only when it is settled, not restored/invalidated, and newer than `at`. */
function freshAfter<T>(client: QueryClient, key: readonly unknown[], at: number): T | undefined {
  const query = client.getQueryCache().find<T>({ queryKey: key, exact: true });
  if (!query || isRestored(query) || query.state.status !== "success" || query.state.isInvalidated || query.state.dataUpdatedAt <= at) return undefined;
  return query.state.data;
}

const hasQuery = computed(() => q.value.trim().length > 0);
const pinnedHidden = computed(() => pinnedFolded.value && !hasQuery.value);
const filteringSessions = computed(() => sessionsOnly.value && !hasQuery.value);
const visited = computed(() => visitedAt(props.me.id));
const view = computed(() => sidebarGroups(projects.data.value ?? [], q.value, filteringSessions.value));
const sorter = useDragSort({ enabled: () => !hasQuery.value, onDrop: (_group, ids, before) => void saveProjectOrder(qc, before, ids) });
const current = computed(() => (projects.data.value ?? []).find((p) => p.id === pid.value));
const waitingCount = useInboxCount();
const targetPid = computed(() => targetProjectId(projects.data.value ?? [], pid.value, lastProject.value, visited.value));

const recentItems = computed(() =>
  filteringSessions.value
    ? []
    : sidebarThreads({
        projects: projects.data.value,
        q: q.value,
        recents: recentThreads(props.me.id),
        visited: visited.value,
        fallbackPid: current.value && !isSession(current.value) ? current.value.id : "",
        threadsOf,
      }),
);

// Prune stored recent threads only when a fresh, non-invalidated list fetched after `r.at` confirms deletion/archival.
watchEffect(() => {
  void cacheTick.value;
  for (const r of recentThreads(props.me.id)) {
    const freshProjects = freshAfter<ProjectView[]>(qc, keys.projects, r.at);
    if (freshProjects && !freshProjects.some((p) => p.id === r.pid)) {
      forgetThread(props.me.id, r.pid, r.no);
      continue;
    }
    const freshThreads = freshAfter<ThreadView[]>(qc, keys.threads(r.pid), r.at);
    if (freshThreads && threadGone(freshThreads, r.no)) forgetThread(props.me.id, r.pid, r.no);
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

function openProjects() {
  sessionsOnly.value = false;
  nav();
}

function closeSearch() {
  q.value = "";
  searching.value = false;
}

function toggleSearch() {
  if (searching.value) return closeSearch();
  searching.value = true;
  void nextTick(() => searchInput.value?.focus());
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
        :placeholder="$t('搜索项目、会话或 #任务')"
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

    <div class="scroll-thin min-h-0 flex-1 overflow-y-auto overflow-x-hidden overscroll-y-contain px-3 pt-1 max-md:pb-20 md:pb-3">
      <div v-if="!hasQuery" class="flex flex-col gap-0.5">
        <div class="group relative">
          <SideLink to="/projects" @navigate="openProjects">
            <template #icon><FolderKanban /></template>
            {{ $t("项目") }}
          </SideLink>
          <RouterLink
            to="/projects/new"
            :aria-label="$t('新建项目')"
            :title="$t('新建项目')"
            class="absolute right-1.5 top-1/2 hidden -translate-y-1/2 rounded-md p-1 text-muted-foreground hover:bg-accent hover:text-foreground focus-visible:flex group-hover:flex touch:flex"
            @click="nav"
          >
            <Plus class="size-4" />
          </RouterLink>
        </div>
        <SideLink :active="sessionsOnly" @click="sessionsOnly = !sessionsOnly">
          <template #icon><CodeXml /></template>
          {{ $t("普通会话") }}
        </SideLink>
        <SideLink :to="targetPid ? `/projects/${targetPid}/deliverables` : '/projects'" @navigate="nav">
          <template #icon><LayoutGrid /></template>
          {{ $t("资料库") }}
        </SideLink>
        <SideLink @click="openSchedules">
          <template #icon><Clock :stroke-width="1.8" /></template>
          {{ $t("定时任务") }}
        </SideLink>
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
        <div v-if="g.id !== 'pinned' || !pinnedHidden" class="flex flex-col gap-px" :data-drag-group="g.id">
          <ProjectRow
            v-for="p in sorter.order(g.id, g.items)"
            :key="p.id"
            :project="p"
            :current="p.id === pid"
            :data-drag-id="p.id"
            :class="cn(!hasQuery && 'select-none [-webkit-touch-callout:none]', sorter.dragging.value === p.id && 'z-10 cursor-grabbing bg-panel shadow-md ring-1 ring-border')"
            @pointerdown="(e: PointerEvent) => sorter.press(e, g.id, p.id, g.items.map((x) => x.id))"
            @navigate="nav"
          />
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
        <span class="block px-2.5 pb-1.5 text-xs text-muted-foreground">{{ hasQuery ? $t("任务") : $t("最近任务") }}</span>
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

    <SidebarFooter :me="me" @navigate="nav" />
    <SchedulesDialog v-if="targetPid" v-model:open="schedulesOpen" :pid="targetPid" />
  </nav>
</template>
