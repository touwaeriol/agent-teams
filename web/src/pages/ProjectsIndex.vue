<script setup lang="ts">
// /projects: every project as a card (pinned, then the others; archived ones dimmed), a search box
// and 新建项目, with milestone progress, current milestone, waiting badge, drag-to-reorder, and ⋯ menu.
// In the one-column layout (phones) the 项目 tab renders NavBar's large title + ProjectList instead.
import { $t } from "@/i18n";
import { useQueryClient } from "@tanstack/vue-query";
import { FolderPlus, Plus, Search } from "lucide-vue-next";
import { computed, ref } from "vue";
import { RouterLink } from "vue-router";
import { usePrefetchProjects } from "@/api/prefetch";
import { useProjects } from "@/api/queries";
import type { ProjectView } from "@/api/views";
import ProjectIcon from "@/components/app/ProjectIcon.vue";
import ProjectList from "@/components/app/projects/ProjectList.vue";
import { isSession } from "@/components/app/session/session";
import EmptyState from "@/components/common/EmptyState.vue";
import Loading from "@/components/common/Loading.vue";
import { useBoardLink } from "@/components/shell/lastBoard";
import { useNavMode } from "@/components/shell/nav";
import NavButton from "@/components/shell/NavButton.vue";
import NewMenu from "@/components/shell/NewMenu.vue";
import ProjectMenu from "@/components/shell/ProjectMenu.vue";
import { saveProjectOrder } from "@/components/shell/projectOrder";
import ScrollPage from "@/components/shell/ScrollPage.vue";
import { ROUND_BUTTON } from "@/components/shell/shell";
import { projectMilestoneSummary } from "@/design/home/state";
import { useDragSort } from "@/lib/dragSort";
import { usePlatform } from "@/lib/platform";
import { cn, timeAgo } from "@/lib/utils";
import { projectGroups } from "./projects";

const projects = useProjects();
const qc = useQueryClient();
const q = ref("");
const searching = ref(false);
const linkOf = useBoardLink();
const prefetchOf = usePrefetchProjects();
const mode = useNavMode();
const android = usePlatform().platform === "android";
const groups = computed(() => projectGroups(projects.data.value ?? [], q.value));
const none = computed(() => (projects.data.value ?? []).every((p) => p.kind === "session"));

const projectLink = (p: ProjectView) => (isSession(p) ? linkOf(p) : `/projects/${p.id}/overview`);
const milestoneOf = (pid: string) => projectMilestoneSummary(pid);

const sorter = useDragSort({
  enabled: () => !q.value.trim(),
  onDrop: (_g, ids, before) => void saveProjectOrder(qc, before, ids),
});
</script>

<template>
  <Loading v-if="projects.isLoading.value" class="h-full" />
  <ScrollPage v-else :title="$t('项目')" large>
    <template v-if="!android" #right><NewMenu :button-class="ROUND_BUTTON" placement="bottom-end" /></template>
    <ProjectList v-if="!mode.list" :projects="projects.data.value ?? []" />
    <main v-else class="px-4 pb-14 pt-4 sm:px-8 sm:pt-10">
      <div class="mx-auto flex max-w-[960px] flex-col gap-6">
        <div class="flex items-center gap-2">
          <NavButton />
          <h1 class="min-w-0 flex-1 truncate text-2xl font-semibold">{{ $t("项目") }}</h1>
          <label v-if="searching" class="flex h-8 w-56 min-w-0 shrink items-center gap-2 rounded-lg border px-2 text-muted-foreground">
            <Search class="size-3.5" />
            <input v-model="q" autofocus :placeholder="$t('搜索项目')" class="min-w-0 flex-1 bg-transparent text-[13px] text-foreground outline-none" @keydown.esc="(searching = false), (q = '')" />
          </label>
          <button v-else type="button" :aria-label="$t('搜索项目')" class="rounded-lg p-2 text-muted-foreground hover:bg-accent hover:text-foreground" @click="searching = true">
            <Search class="size-4" />
          </button>
          <!-- Phones: a round + (the label stays for screen readers), so the header never runs out of room. -->
          <RouterLink to="/projects/new" class="inline-flex size-8 shrink-0 items-center justify-center rounded-full bg-primary text-[13px] font-semibold text-primary-foreground hover:bg-primary/90 sm:h-8 sm:w-auto sm:rounded-lg sm:px-3">
            <Plus class="size-4 sm:hidden" :stroke-width="2.2" /><span class="max-sm:sr-only">{{ $t("新建项目") }}</span>
          </RouterLink>
        </div>
        <EmptyState v-if="none" :title="$t('还没有项目')" :description="$t('项目适合长期协作：关联仓库，和项目统筹说需求，它会开讨论串让团队去做。临时的活直接点左上角「新建」开个会话就行。')">
          <template #icon><FolderPlus /></template>
        </EmptyState>
        <p v-else-if="groups.length === 0" class="text-[13px] text-muted-foreground">{{ $t("没有匹配的项目") }}</p>
        <section v-for="g in groups" :key="g.title" class="flex flex-col gap-3">
          <h2 class="text-[13px] text-muted-foreground">{{ g.title }}</h2>
          <div class="grid gap-3 page-sm:grid-cols-2" :data-drag-group="g.id">
            <div
              v-for="p in sorter.order(g.id, g.items)"
              :key="p.id"
              :data-drag-id="p.id"
              :class="
                cn(
                  'group relative flex min-w-0 flex-col rounded-xl border border-border/80 bg-panel transition-colors hover:border-input hover:bg-raised/45',
                  p.archived && 'opacity-60',
                  sorter.dragging.value === p.id && 'z-10 shadow-lg ring-1 ring-ring',
                )
              "
            >
              <RouterLink
                :to="projectLink(p)"
                class="flex min-w-0 flex-1 flex-col gap-2.5 px-4 py-3.5"
                data-testid="project-card"
                v-on="prefetchOf(p.id)"
                @pointerdown="(e: PointerEvent) => sorter.press(e, g.id, p.id, g.items.map((x) => x.id))"
              >
                <span class="flex min-w-0 items-center gap-3 pr-7">
                  <ProjectIcon :project="p" :size="32" />
                  <span class="min-w-0 flex-1 truncate text-[14px] font-semibold text-foreground">{{ p.name }}</span>
                  <span
                    v-if="p.waiting > 0"
                    class="flex h-5 min-w-5 shrink-0 items-center justify-center rounded-full bg-[#C2570C] px-1.5 text-xs font-semibold text-white"
                    :aria-label="`${p.waiting} 件等你处理`"
                  >
                    {{ p.waiting }}
                  </span>
                </span>
                <span v-if="!p.archived && milestoneOf(p.id).segments.length > 0" class="flex items-center gap-1" aria-hidden="true">
                  <span
                    v-for="(seg, idx) in milestoneOf(p.id).segments"
                    :key="idx"
                    :class="cn('h-1 flex-1 rounded-full', seg === 'done' ? 'bg-[#2E7D4F]' : seg === 'active' ? 'bg-[#2F6FDB]' : 'bg-border')"
                  />
                </span>
                <span class="flex items-center justify-between gap-2 text-xs text-muted-foreground">
                  <span class="min-w-0 flex-1 truncate">{{ p.archived ? $t("已归档") : milestoneOf(p.id).line }}</span>
                  <span class="shrink-0 text-muted-foreground/80">{{ timeAgo(p.updated_at) }}</span>
                </span>
              </RouterLink>
              <span class="absolute right-2 top-3 flex items-center">
                <ProjectMenu :project="p" />
              </span>
            </div>
          </div>
        </section>
      </div>
    </main>
  </ScrollPage>
</template>
