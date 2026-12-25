<script setup lang="ts">
// The 项目 tab in the one-column layout (#107 design §2, §5): a search field, 已置顶 / 会话 / 其他项目 as grouped lists
// in the stable project order (#88) with milestone progress and current milestone, then 最近讨论串, three rows until 查看全部 (#116).
// Pull to refresh; swipe a row to pin or archive it (with 撤销); long press for its menu (ActionSheet, with 项目设置),
// or long press and move to reorder within its group (not while searching).
import { useQueryClient } from "@tanstack/vue-query";
import { Archive, ArchiveRestore, CodeXml, FolderPlus, Pencil, Pin, PinOff, Search, Settings, Trash2 } from "lucide-vue-next";
import { computed, ref } from "vue";
import { useRouter } from "vue-router";
import { usePrefetchProjects } from "@/api/prefetch";
import { currentUserId, keys } from "@/api/queries";
import type { ProjectView, ThreadView } from "@/api/views";
import ProjectIcon from "@/components/app/ProjectIcon.vue";
import { isSession } from "@/components/app/session/session";
import ThreadMark from "@/components/app/ThreadMark.vue";
import ActionSheet, { type SheetAction } from "@/components/common/ActionSheet.vue";
import ConfirmAction from "@/components/common/ConfirmAction.vue";
import EmptyState from "@/components/common/EmptyState.vue";
import Field from "@/components/common/Field.vue";
import FormDialog from "@/components/common/FormDialog.vue";
import GroupedList from "@/components/common/GroupedList.vue";
import ListRow from "@/components/common/ListRow.vue";
import PullToRefresh from "@/components/common/PullToRefresh.vue";
import SwipeRow, { type SwipeAction } from "@/components/common/SwipeRow.vue";
import { useBoardLink } from "@/components/shell/lastBoard";
import NewMenu from "@/components/shell/NewMenu.vue";
import { useProjectActions, type ProjectPatch } from "@/components/shell/projectActions";
import { saveProjectOrder } from "@/components/shell/projectOrder";
import { sidebarThreads } from "@/components/shell/projects";
import { projectMilestoneSummary } from "@/design/home/state";
import { $t } from "@/i18n";
import { useDragSort } from "@/lib/dragSort";
import { usePlatform } from "@/lib/platform";
import { recentThreads, visitedAt } from "@/lib/recentNav";
import { threadMark } from "@/lib/threadList";
import { toast } from "@/lib/toast";
import { cn, timeAgo } from "@/lib/utils";
import { projectGroups, recentPreview } from "@/pages/projects";

const props = defineProps<{ projects: ProjectView[] }>();
const qc = useQueryClient();
const router = useRouter();
const android = usePlatform().platform === "android";
const linkOf = useBoardLink();
const prefetchOf = usePrefetchProjects();
const q = ref("");
const groups = computed(() => projectGroups(props.projects, q.value, true));
const byId = computed(() => new Map(props.projects.map((p) => [p.id, p])));
/** The sidebar's 最近讨论串 (threads from the query cache, nothing fetched): phones have no sidebar. */
const recent = computed(() => {
  const user = currentUserId(qc);
  return sidebarThreads({ projects: props.projects, q: q.value, recents: recentThreads(user), visited: visitedAt(user), threadsOf: (pid) => qc.getQueryData<ThreadView[]>(keys.threads(pid)) });
});
const recentExpanded = ref(false);
const recentShown = computed(() => recentPreview(recent.value, recentExpanded.value, q.value));
const refresh = () => qc.refetchQueries({ queryKey: keys.projects });

// Pin / archive / rename / delete: the sidebar menu's actions. Swipes and the menu's pin / archive can be undone.
const { update, remove } = useProjectActions();
function patch(p: ProjectView, body: ProjectPatch, done?: string) {
  const undo: ProjectPatch = Object.fromEntries(Object.keys(body).map((k) => [k, p[k as keyof ProjectPatch]]));
  update.mutate({ id: p.id, body }, { onSuccess: () => done && toast(done, { label: $t("撤销"), onClick: () => update.mutate({ id: p.id, body: undo }) }) });
}
const pin = (p: ProjectView) => patch(p, { pinned: !p.pinned }, p.pinned ? $t("已取消置顶") : $t("已置顶"));
const archive = (p: ProjectView) => patch(p, { archived: !p.archived }, p.archived ? $t("已恢复") : $t("已归档"));

/** Left swipe, right to left: 归档 (full swipe, with 撤销) next to the finger, then 置顶. */
function swipes(p: ProjectView): SwipeAction[] {
  const arch: SwipeAction = p.archived
    ? { key: "archive", label: $t("恢复"), color: "#2F6FDB", fullSwipe: true }
    : { key: "archive", label: $t("归档"), color: android ? "#5E5B55" : "#8E8E93", fullSwipe: true };
  return [arch, { key: "pin", label: p.pinned ? $t("取消置顶") : $t("置顶"), color: "#C8622A" }];
}
const SWIPE: Record<string, (p: ProjectView) => void> = { pin, archive };

// Long press: the menu; long press and move: reorder (saved like the sidebar's).
const menuFor = ref<ProjectView | null>(null);
const menuOpen = computed({ get: () => menuFor.value !== null, set: (v: boolean) => v || (menuFor.value = null) });
const sorter = useDragSort({
  enabled: () => !q.value.trim(),
  onDrop: (_g, ids, before) => void saveProjectOrder(qc, before, ids),
  onHold: (_g, id) => (menuFor.value = byId.value.get(id) ?? null),
});
const menuActions = computed<SheetAction[]>(() => {
  const p = menuFor.value;
  if (!p) return [];
  const actions: SheetAction[] = [];
  if (!isSession(p)) actions.push({ key: "settings", label: $t("项目设置"), icon: Settings });
  actions.push(
    { key: "pin", label: p.pinned ? $t("取消置顶") : $t("置顶"), icon: p.pinned ? PinOff : Pin },
    { key: "rename", label: $t("重命名"), icon: Pencil },
    { key: "archive", label: p.archived ? $t("恢复") : $t("归档"), icon: p.archived ? ArchiveRestore : Archive },
    { key: "delete", label: $t("删除"), icon: Trash2, danger: true },
  );
  return actions;
});
const target = ref<ProjectView | null>(null);
const renaming = ref(false);
const deleting = ref(false);
const name = ref("");
const MENU: Record<string, (p: ProjectView) => void> = {
  settings: (p) => void router.push(`/projects/${p.id}/settings`),
  pin,
  archive,
  rename: (p) => ((target.value = p), (name.value = p.name), (renaming.value = true)),
  delete: (p) => ((target.value = p), (deleting.value = true)),
};
const onMenu = (key: string) => menuFor.value && MENU[key]?.(menuFor.value);
const rename = () => target.value && update.mutate({ id: target.value.id, body: { name: name.value.trim() } }, { onSuccess: () => (renaming.value = false) });

const subtitle = (p: ProjectView) => [timeAgo(p.updated_at), p.archived ? $t("已归档") : null].filter(Boolean).join(" · ");
const rowLink = (p: ProjectView) => (isSession(p) ? linkOf(p) : `/projects/${p.id}/overview`);
const milestoneOf = (pid: string) => projectMilestoneSummary(pid);

/** Where 新建 is on this platform: the NavBar's + (iOS) or the FAB (Android). */
const emptyHint = computed(() =>
  android
    ? $t("项目适合长期协作：关联仓库，和项目统筹说需求，它会开讨论串让团队去做。点右下角的 + 新建项目，临时的活新建一个会话就行。")
    : $t("项目适合长期协作：关联仓库，和项目统筹说需求，它会开讨论串让团队去做。点右上角的 + 新建项目，临时的活新建一个会话就行。"),
);
/** A drag (long press and move) owns the finger: no pull to refresh, no swipes meanwhile. */
const dragging = computed(() => sorter.dragging.value !== null);
</script>

<template>
  <PullToRefresh :refresh="refresh" :disabled="dragging" class="flex flex-1 flex-col pb-6">
    <label class="at-search mx-4 mb-3 flex items-center gap-2 text-muted-foreground">
      <Search class="size-[1.1em] shrink-0" />
      <input v-model="q" type="search" enterkeyhint="search" :placeholder="$t('搜索项目')" class="min-w-0 flex-1 bg-transparent text-base text-foreground outline-none" />
    </label>
    <EmptyState v-if="projects.length === 0" class="mx-4" :title="$t('还没有项目')" :description="emptyHint" data-testid="projects-empty">
      <template #icon><FolderPlus /></template>
    </EmptyState>
    <p v-else-if="groups.length === 0" class="px-8 py-6 text-center text-[13px] text-muted-foreground">{{ $t("没有匹配的项目") }}</p>
    <GroupedList v-for="g in groups" :key="g.id" :header="g.title">
      <div :data-drag-group="g.id">
        <SwipeRow v-for="p in sorter.order(g.id, g.items)" :key="p.id" :trailing="swipes(p)" :disabled="dragging" @action="(k) => SWIPE[k]?.(p)">
          <ListRow
            :to="rowLink(p)"
            :title="p.name"
            :dim="p.archived"
            :inset="68"
            :data-drag-id="p.id"
            :class="cn('select-none', sorter.dragging.value === p.id && 'z-10 shadow-lg ring-1 ring-border')"
            data-testid="project-row"
            v-on="prefetchOf(p.id)"
            @pointerdown="(e: PointerEvent) => sorter.press(e, g.id, p.id, g.items.map((x) => x.id))"
          >
            <template #leading>
              <span v-if="isSession(p)" class="flex size-10 shrink-0 items-center justify-center at-icon-tile bg-raised text-muted-foreground"><CodeXml class="size-5" /></span>
              <ProjectIcon v-else :project="p" :size="40" />
            </template>
            <template #subtitle>
              <span v-if="isSession(p) || p.archived">{{ subtitle(p) }}</span>
              <span v-else-if="milestoneOf(p.id).segments.length > 0" class="mt-0.5 flex flex-col gap-1 whitespace-normal">
                <span class="truncate text-[13px] leading-[17px] text-muted-foreground">{{ milestoneOf(p.id).line }}</span>
                <span class="flex items-center gap-2">
                  <span class="flex w-14 shrink-0 items-center gap-0.5" aria-hidden="true">
                    <span
                      v-for="(seg, idx) in milestoneOf(p.id).segments"
                      :key="idx"
                      :class="cn('h-[3px] flex-1 rounded-full', seg === 'done' ? 'bg-[#2E7D4F]' : seg === 'active' ? 'bg-[#2F6FDB]' : 'bg-border')"
                    />
                  </span>
                  <span class="truncate text-xs leading-4 text-muted-foreground/80">{{ subtitle(p) }}</span>
                </span>
              </span>
              <span v-else>{{ milestoneOf(p.id).line }} · {{ subtitle(p) }}</span>
            </template>
            <template v-if="p.waiting > 0" #trailing>
              <span class="flex h-5 min-w-5 items-center justify-center rounded-full bg-[#C2570C] px-1.5 text-xs font-semibold text-white" :aria-label="$t('{n} 件等你处理', { n: p.waiting })">{{ p.waiting }}</span>
            </template>
          </ListRow>
        </SwipeRow>
      </div>
    </GroupedList>
    <GroupedList v-if="recent.length > 0" :header="$t('最近讨论串')" data-testid="recent-threads">
      <ListRow v-for="item in recentShown.shown" :key="`${item.pid}:${item.no}`" :to="`/projects/${item.pid}/threads/${item.no}`" :title="item.thread?.title ? `#${item.no} ${item.thread.title}` : `#${item.no}`" :subtitle="item.projectName || undefined" :inset="44">
        <template #leading>
          <span class="flex w-4 shrink-0 justify-center"><ThreadMark v-if="item.thread" :thread="item.thread" :mark="threadMark(item.thread)" class="!mt-0" /></span>
        </template>
      </ListRow>
      <ListRow v-if="recentShown.hidden > 0" :title="$t('查看全部')" :chevron="false" :inset="44" class="!text-brand" data-testid="recent-threads-more" @click="recentExpanded = true">
        <template #leading><span class="w-4 shrink-0" /></template>
      </ListRow>
    </GroupedList>
    <div v-if="android" class="pointer-events-none sticky bottom-4 z-10 mt-auto flex justify-end pr-4">
      <NewMenu button-class="at-fab" placement="bottom-end" />
    </div>
  </PullToRefresh>
  <ActionSheet v-model:open="menuOpen" :title="menuFor?.name" :actions="menuActions" @select="onMenu" />
  <FormDialog v-model:open="renaming" :title="$t('重命名项目')" :submit-label="$t('保存')" :busy="update.isPending.value" :disabled="!name.trim()" @submit="rename">
    <Field v-slot="{ id }" :label="$t('项目名称')">
      <el-input :id="id" v-model="name" />
    </Field>
  </FormDialog>
  <ConfirmAction
    v-model:open="deleting"
    :title="$t('删除项目「{name}」？', { name: target?.name ?? '' })"
    :description="$t('会关闭全部会话，连同讨论串记录一起删掉，不能恢复。')"
    :confirm-label="$t('删除')"
    @confirm="target && remove.mutate(target.id)"
  />
</template>

<style>
.at-fab { display: inline-flex; width: 56px; height: 56px; align-items: center; justify-content: center; border-radius: 16px; background: hsl(var(--brand)); color: #fff; font-weight: 500; box-shadow: 0 3px 8px rgb(0 0 0 / 0.2); pointer-events: auto; }
</style>
