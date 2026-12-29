<script setup lang="ts">
// The project home, the first page of a project: what waits on the user, the tasks by milestone, and on the side what
// the observer noticed, what changed since the last visit, the newest deliverables and the project memory; a message box
// to the coordinator at the bottom. One column up to lg, in that order. ?edit=1 opens the milestones for editing.
import { $t } from "@/i18n";
import { MoreHorizontal, Pin } from "lucide-vue-next";
import { computed, ref, watch } from "vue";
import { useRoute, useRouter } from "vue-router";
import { projects as projectActions } from "@/api/actions";
import { errorText, useAction } from "@/api/mutations";
import { keys, useHome, useMilestones, useRoles } from "@/api/queries";
import EnablePush from "@/components/app/EnablePush.vue";
import WaitingCards from "@/components/app/cards/WaitingCards.vue";
import MilestoneList from "@/components/app/milestones/MilestoneList.vue";
import { SELECTION_BOTTOM, SELECTION_TOP } from "@/components/app/milestones/milestones";
import { useSplitting } from "@/components/app/milestones/useSplitting";
import EmptyState from "@/components/common/EmptyState.vue";
import IconMenu from "@/components/common/IconMenu.vue";
import Loading from "@/components/common/Loading.vue";
import ProjectTabs from "@/components/shell/ProjectTabs.vue";
import ScrollPage from "@/components/shell/ScrollPage.vue";
import { useSingleColumn } from "@/components/shell/nav";
import { ROUND_BUTTON } from "@/components/shell/shell";
import { addressMissing, tellNoHome } from "@/lib/oldServer";
import ChangesBox from "./overview/ChangesBox.vue";
import DeliverablesBox from "./overview/DeliverablesBox.vue";
import FindingList from "./overview/FindingList.vue";
import HomeComposer from "./overview/HomeComposer.vue";
import HomeHeader from "./overview/HomeHeader.vue";
import { endedCut, HOME_ENDED, homeLine, teamSummary } from "./overview/logic";
import MemoryBox from "./overview/MemoryBox.vue";
import { projectPages } from "./overview/pages";
import SideBox from "./overview/SideBox.vue";
import { useVisit } from "./overview/useVisit";

const route = useRoute();
const router = useRouter();
const pid = computed(() => String(route.params.pid ?? ""));
const query = useHome(pid);
const home = computed(() => query.data.value);
/** A server from before the home page: the project's first page is the coordinator's, as it was. */
const noHome = computed(() => addressMissing(query.error.value));
watch(noHome, (none) => {
  if (!none) return;
  tellNoHome();
  void router.replace(`/projects/${pid.value}`);
}, { immediate: true });
const roles = useRoles();
const milestones = useMilestones(pid);
const threads = computed(() => home.value?.threads ?? []);
const splitting = useSplitting(pid, threads);
const visit = useVisit(() => pid.value, () => (query.isFetching.value ? undefined : home.value));

const repos = computed(() => home.value?.project.repos?.map((r) => r.repo).join("、") || $t("未关联仓库"));
const line = computed(() => (milestones.data.value ? homeLine(milestones.data.value, threads.value, splitting.value) : ""));
// The draft has its own place below: not a second time above it.
const waiting = computed(() => home.value?.waiting.filter((w) => w.kind !== "milestones") ?? []);
const waitingNote = computed(() => {
  if (!line.value || splitting.value) return "none";
  if (waiting.value.length) return "some";
  return milestones.data.value?.state === "draft" ? "none" : "clear";
});
const editing = computed({
  get: () => route.query.edit === "1",
  set: (on) => void router.replace({ query: { ...route.query, edit: on ? "1" : undefined } }),
});

/** Tasks are picked in the list: on phones their actions take the message box's place. */
const picking = ref(false);
const single = useSingleColumn();
/** Phones show the start of the goal; a tap shows all of it. */
const goalOpen = ref(false);
watch(pid, () => (goalOpen.value = false));

const pin = useAction((pinned: boolean) => projectActions.update(pid.value, { pinned }), {
  invalidate: () => [keys.projects, keys.project(pid.value), keys.home(pid.value)],
});
const togglePin = () => home.value && pin.mutate(!home.value.project.pinned);
const openTask = (no: number) => void router.push(`/projects/${pid.value}/threads/${no}`);
</script>

<template>
  <div class="relative flex h-full min-h-0 min-w-0 flex-1 flex-col overflow-hidden" data-project-overview>
    <div :id="SELECTION_TOP" />
    <HomeHeader :pid="pid" :project="home?.project" @pin="togglePin" />
    <ScrollPage class="min-h-0">
      <template #bar><ProjectTabs :pid="pid" current="home" /></template>
      <template #right>
        <button
          v-if="home"
          type="button"
          :aria-label="home.project.pinned ? $t('取消置顶') : $t('置顶')"
          :aria-pressed="home.project.pinned"
          :class="[ROUND_BUTTON, home.project.pinned && 'text-brand']"
          data-overview-pin
          @click="togglePin"
        >
          <Pin :class="['size-5', home.project.pinned && 'fill-current']" :stroke-width="1.8" />
        </button>
        <IconMenu :label="$t('更多')" :button-class="ROUND_BUTTON" @command="(to: string) => router.push(to)">
          <MoreHorizontal class="size-5" :stroke-width="1.8" />
          <template #menu>
            <el-dropdown-item v-for="p in projectPages(pid)" :key="p.to" :command="p.to"><component :is="p.icon" /> {{ p.label }}</el-dropdown-item>
          </template>
        </IconMenu>
      </template>

      <EmptyState v-if="!home && query.error.value && !noHome" class="m-4" :title="$t('打不开项目首页')" :description="errorText(query.error.value)">
        <template #action><el-button size="small" @click="query.refetch()">{{ $t("重试") }}</el-button></template>
      </EmptyState>
      <Loading v-else-if="!home" class="flex-1" />
      <main v-else class="px-4 pb-6 pt-2.5 page-sm:px-6 page-sm:pb-8 page-sm:pt-5">
        <div class="mx-auto flex max-w-[1120px] flex-col gap-3 page-sm:gap-4">
          <EnablePush />
          <header class="flex flex-col gap-1">
            <h1 class="at-wrap text-xl font-semibold tracking-tight page-sm:text-[22px]">{{ home.project.name }}</h1>
            <component
              :is="single ? 'button' : 'p'"
              v-if="home.project.goal"
              v-bind="single && { type: 'button', 'aria-expanded': goalOpen }"
              :class="['at-wrap text-left text-[13.5px] leading-5 text-muted-foreground', single && !goalOpen && 'line-clamp-2']"
              data-project-goal
              @click="goalOpen = !goalOpen"
            >
              {{ home.project.goal }}
            </component>
            <p class="at-wrap text-[13.5px] leading-5" data-overview-status>
              {{ line }}<template v-if="waitingNote !== 'none'">{{ $t("，") }}<span v-if="waitingNote === 'some'" class="font-semibold text-warn">{{ $t("有 {n} 件事等你", { n: waiting.length }) }}</span><span v-else class="text-muted-foreground">{{ $t("现在没有等你处理的事") }}</span></template>
            </p>
            <p class="mt-0.5 flex flex-wrap items-center gap-x-1 gap-y-0.5 text-xs text-muted-foreground">
              <span class="min-w-0 break-all font-mono single:max-w-[220px] single:truncate">{{ repos }}</span>
              <span>· {{ $t("工作方式") }} {{ home.project.work_mode === "worktree" ? "worktree" : $t("独立克隆") }}</span>
              <span v-if="roles.data.value?.roles" class="single:hidden">· {{ $t("团队模板：{roles}", { roles: teamSummary(roles.data.value.roles) }) }}</span>
            </p>
          </header>

          <div :class="['grid grid-cols-1 items-start gap-5', !splitting && 'lg:grid-cols-[minmax(0,1fr)_320px]']">
            <div class="flex min-w-0 flex-col gap-4">
              <WaitingCards :items="waiting" :threads="threads" collapsed />
              <MilestoneList v-model:editing="editing" v-model:picking="picking" selectable :pid="pid" :threads="threads" :waiting="waiting" @open="openTask" />
              <p v-if="milestones.data.value?.done === undefined && endedCut(threads)" class="text-xs text-muted-foreground">{{ $t("这里只带最近结束的 {n} 个任务，更早的在统筹页的任务列表里。", { n: HOME_ENDED }) }}</p>
            </div>
            <aside v-if="!splitting" class="flex min-w-0 flex-col gap-3.5">
              <SideBox :title="$t('值得关注')" :count="home.findings.length" :to="`/projects/${pid}/observer`" :link="$t('观察员')" :brief="home.findings.length ? undefined : $t('暂无提醒')" data-findings-box><FindingList :pid="pid" :findings="home.findings" /></SideBox>
              <ChangesBox :key="pid" :visit="visit" />
              <DeliverablesBox :pid="pid" :items="home.recent_deliverables" />
              <MemoryBox :pid="pid" />
            </aside>
          </div>
        </div>
      </main>
    </ScrollPage>
    <div class="relative shrink-0">
      <HomeComposer v-if="home" :key="pid" :pid="pid" :inert="picking && single" />
      <div :id="SELECTION_BOTTOM" />
    </div>
  </div>
</template>
