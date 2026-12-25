<script setup lang="ts">
// Project home (/projects/:pid/overview): the first stop when entering a project.
// Top bar holds ProjectSwitcher, ProjectTabs (首页 / 统筹), and compact icon / ⋯ actions
// (置顶, 资料库, 项目文件, 办公室, 项目设置). Summary header states project name, one-line goal,
// one-line live status, and subtle repo/work-mode metadata.
// Desktop is two columns: [WaitingCards (collapsed), MilestoneList] + [值得关注, 你上次看过之后, 最近交付物, 项目记忆];
// tablet and phone stack into a single column in that exact order.
// Bottom sticks a Composer wired to the coordinator; sending posts the message and opens /projects/:pid.
import { $t } from "@/i18n";
import { FolderOpen, Library, MoreHorizontal, Pin, PinOff, Settings, Users } from "lucide-vue-next";
import { computed } from "vue";
import { useRoute, useRouter } from "vue-router";
import { projects as projectActions } from "@/api/actions";
import { errorText, useAction } from "@/api/mutations";
import { useSendMessage } from "@/api/pending";
import { keys, useCoordinator, useMe, useOverview, useRoles, useWaiting } from "@/api/queries";
import { useAttachments, type PendingImage } from "@/components/app/attachments";
import type { MessageRef } from "@/components/app/composer/assist";
import Composer from "@/components/app/Composer.vue";
import EmptyState from "@/components/common/EmptyState.vue";
import IconButton from "@/components/common/IconButton.vue";
import IconMenu from "@/components/common/IconMenu.vue";
import Loading from "@/components/common/Loading.vue";
import NavButton from "@/components/shell/NavButton.vue";
import { useSingleColumn } from "@/components/shell/nav";
import ProjectSwitcher from "@/components/shell/ProjectSwitcher.vue";
import ProjectTabs from "@/components/shell/ProjectTabs.vue";
import ScrollPage from "@/components/shell/ScrollPage.vue";
import { ROUND_BUTTON } from "@/components/shell/shell";
import AttentionBox from "@/design/home/AttentionBox.vue";
import ChangesBox from "@/design/home/ChangesBox.vue";
import MilestoneList from "@/design/home/MilestoneList.vue";
import ObserverPage from "@/design/home/ObserverPage.vue";
import RecentDeliverablesBox from "@/design/home/RecentDeliverablesBox.vue";
import { getProjectPlan, overviewStatusParts, resolvePlanState } from "@/design/home/state";
import WaitingCards from "@/design/work/WaitingCards.vue";
import { waitingCount } from "@/lib/inbox";
import { draftKey } from "@/lib/persist";
import { teamSummary } from "./overview/logic";
import MemoryBox from "./overview/MemoryBox.vue";

const route = useRoute();
const router = useRouter();
const single = useSingleColumn();
const pid = computed(() => String(route.params.pid ?? ""));
const overview = useOverview(pid);
const waiting = useWaiting(pid);
const roles = useRoles();
const coordinator = useCoordinator(pid);
const me = useMe();

const o = computed(() => overview.data.value);
const plan = computed(() => getProjectPlan(pid.value));
const effectiveState = computed(() => resolvePlanState(route.query.plan, plan.value.state));
const goalText = computed(() => plan.value.goal || o.value?.project.description || "");
const repos = computed(() => {
  if (o.value?.project.repos?.length) return o.value.project.repos.map((r) => r.repo).join("、");
  const legacyRepo = (o.value?.project as { repo?: string | null } | undefined)?.repo;
  return legacyRepo || $t("未关联仓库");
});

const waitingTotal = computed(() => {
  const w = waiting.data.value ?? o.value?.waiting;
  return w ? waitingCount(w) : (o.value?.project.waiting ?? 0);
});

const statusParts = computed(() => overviewStatusParts(plan.value, effectiveState.value, o.value?.threads ?? [], waitingTotal.value));

const pin = useAction((pinned: boolean) => projectActions.update(pid.value, { pinned }), {
  invalidate: () => [keys.projects, keys.project(pid.value), keys.overview(pid.value)],
});

const MENU_COMMANDS: Record<string, () => void> = {
  pin: () => o.value && pin.mutate(!o.value.project.pinned),
  deliverables: () => void router.push(`/projects/${pid.value}/deliverables`),
  files: () => void router.push(`/projects/${pid.value}/files`),
  office: () => void router.push(`/projects/${pid.value}/office`),
  settings: () => void router.push(`/projects/${pid.value}/settings`),
};
const onMenu = (cmd: string) => MENU_COMMANDS[cmd]?.();

const openTask = (no: number) => void router.push(`/projects/${pid.value}/threads/${no}`);

// Bottom fixed composer wired to the project coordinator; sending enters /projects/:pid.
const cid = computed(() => coordinator.data.value?.conversation_id ?? "");
const coordinatorName = computed(() => coordinator.data.value?.employee.name ?? "统筹");
const draft = computed(() => draftKey(me.data.value?.id ?? (me.isError.value ? "anon" : undefined), pid.value, cid.value || "home"));
const attachments = useAttachments(() => pid.value, undefined, draft);
const sendToCoordinator = useSendMessage(() => cid.value, {
  draft: () => draft.value,
  attachments,
  assist: () => ({ scope: "coordinator", pid: pid.value, cid: cid.value }),
});

async function onSendFromHome(text: string, images: string[], refs: MessageRef[], taken: PendingImage[]) {
  if (cid.value) {
    void sendToCoordinator(text, images, refs, taken);
  }
  await router.push(`/projects/${pid.value}`);
}
</script>

<template>
  <ObserverPage v-if="route.query.observer === '1'" />
  <div v-else class="flex h-full min-h-0 min-w-0 flex-1 flex-col overflow-hidden" data-project-overview>
    <!-- Desktop & tablet top bar (hidden in single-column mobile layout where ScrollPage's NavBar shows) -->
    <header class="flex h-14 shrink-0 items-center justify-between gap-2 border-b bg-background px-2.5 single:hidden page-sm:px-4" data-overview-header>
      <div class="flex min-w-0 items-center gap-1.5">
        <NavButton />
        <ProjectSwitcher v-if="o" :project="o.project" />
        <span v-else class="truncate px-2 text-sm font-semibold">{{ $t("项目首页") }}</span>
        <ProjectTabs :pid="pid" current="home" />
      </div>
      <div class="flex shrink-0 items-center gap-0.5">
        <IconButton
          v-if="o"
          :label="o.project.pinned ? $t('取消置顶') : $t('置顶')"
          :active="o.project.pinned"
          :class="o.project.pinned ? '!text-[#C8622A]' : undefined"
          @click="pin.mutate(!o.project.pinned)"
        >
          <Pin :class="['size-[17px]', o.project.pinned && 'fill-current']" :stroke-width="1.8" />
        </IconButton>
        <IconButton :label="$t('资料库')" :to="`/projects/${pid}/deliverables`">
          <Library :stroke-width="1.8" />
        </IconButton>
        <IconButton :label="$t('办公室')" :to="`/projects/${pid}/office`" class="hidden page-sm:flex">
          <Users :stroke-width="1.8" />
        </IconButton>
        <IconButton :label="$t('项目设置')" :to="`/projects/${pid}/settings`">
          <Settings :stroke-width="1.8" />
        </IconButton>
        <IconMenu :label="$t('更多')" @command="onMenu">
          <MoreHorizontal :stroke-width="1.8" />
          <template #menu>
            <el-dropdown-item v-if="o" command="pin">
              <component :is="o.project.pinned ? PinOff : Pin" /> {{ o.project.pinned ? $t("取消置顶") : $t("置顶") }}
            </el-dropdown-item>
            <el-dropdown-item command="deliverables"><Library /> {{ $t("资料库") }}</el-dropdown-item>
            <el-dropdown-item command="files"><FolderOpen /> {{ $t("项目文件") }}</el-dropdown-item>
            <el-dropdown-item command="office"><Users /> {{ $t("办公室") }}</el-dropdown-item>
            <el-dropdown-item command="settings" divided><Settings /> {{ $t("项目设置") }}</el-dropdown-item>
          </template>
        </IconMenu>
      </div>
    </header>

    <ScrollPage class="min-h-0 flex-1">
      <template #bar>
        <ProjectTabs :pid="pid" current="home" />
      </template>
      <template #right>
        <button
          v-if="o"
          type="button"
          :aria-label="o.project.pinned ? $t('取消置顶') : $t('置顶')"
          :title="o.project.pinned ? $t('取消置顶') : $t('置顶')"
          :aria-pressed="o.project.pinned"
          :class="[ROUND_BUTTON, o.project.pinned && 'text-[#C8622A]']"
          data-overview-pin
          @click="pin.mutate(!o.project.pinned)"
        >
          <Pin :class="['size-5', o.project.pinned && 'fill-current']" :stroke-width="1.8" />
        </button>
        <IconMenu :label="$t('更多')" :button-class="ROUND_BUTTON" @command="onMenu">
          <MoreHorizontal class="size-5" :stroke-width="1.8" />
          <template #menu>
            <el-dropdown-item command="settings"><Settings /> {{ $t("项目设置") }}</el-dropdown-item>
            <el-dropdown-item command="office"><Users /> {{ $t("办公室") }}</el-dropdown-item>
            <el-dropdown-item command="deliverables"><Library /> {{ $t("资料库") }}</el-dropdown-item>
            <el-dropdown-item command="files"><FolderOpen /> {{ $t("项目文件") }}</el-dropdown-item>
            <el-dropdown-item v-if="o" command="pin" divided>
              <component :is="o.project.pinned ? PinOff : Pin" /> {{ o.project.pinned ? $t("取消置顶") : $t("置顶") }}
            </el-dropdown-item>
          </template>
        </IconMenu>
      </template>

      <EmptyState v-if="overview.error.value" :title="$t('打不开项目首页')" :description="errorText(overview.error.value)" />
      <Loading v-else-if="!o" class="flex-1" />
      <main v-else class="px-4 pb-8 pt-3.5 sm:px-6 sm:pt-5">
        <div class="mx-auto flex max-w-[1120px] flex-col gap-4">
          <!-- Compact summary header: name, one-line goal, one-line status, weakened repo/work-mode info -->
          <header class="flex flex-col gap-1">
            <h1 class="text-xl font-semibold tracking-tight sm:text-[22px]">{{ o.project.name }}</h1>
            <p v-if="goalText" class="at-wrap text-[13.5px] leading-5 text-muted-foreground">{{ goalText }}</p>
            <p class="at-wrap text-[13.5px] leading-5 text-foreground" data-overview-status>
              <span>{{ statusParts.lead }}</span>
              <template v-if="statusParts.waitingText">
                <span>，</span>
                <span :class="statusParts.hasWaiting ? 'font-semibold text-[#C2570C] dark:text-warn' : 'text-muted-foreground'">
                  {{ statusParts.waitingText }}
                </span>
              </template>
              <span>。</span>
            </p>
            <div class="mt-0.5 flex flex-wrap items-center gap-x-2 gap-y-0.5 text-xs text-muted-foreground/75">
              <span class="min-w-0 break-all font-mono">{{ repos }}</span>
              <span aria-hidden="true">·</span>
              <span>{{ $t("工作方式") }} {{ o.project.work_mode === "worktree" ? "worktree" : $t("独立克隆") }}</span>
              <template v-if="roles.data.value?.roles">
                <span aria-hidden="true">·</span>
                <span>{{ $t("团队模板：{roles}", { roles: teamSummary(roles.data.value.roles) }) }}</span>
              </template>
            </div>
          </header>

          <!-- Main + Side columns on desktop (lg ≥ 1024); single column on tablet (834) & phone (390) -->
          <div :class="effectiveState === 'splitting' ? 'flex max-w-[720px] flex-col gap-4' : 'grid grid-cols-1 items-start gap-5 lg:grid-cols-[minmax(0,1fr)_320px]'">
            <div class="flex min-w-0 flex-col gap-4">
              <WaitingCards v-if="effectiveState !== 'splitting'" :pid="pid" collapsed />
              <MilestoneList :pid="pid" :threads="o.threads" @open="openTask" />
            </div>
            <aside v-if="effectiveState !== 'splitting'" class="flex min-w-0 flex-col gap-3.5">
              <AttentionBox v-if="plan.observer" :pid="pid" />
              <ChangesBox :pid="pid" :threads="o.threads" />
              <RecentDeliverablesBox :pid="pid" :items="o.recent_deliverables ?? []" />
              <MemoryBox :pid="pid" :overview="o" />
            </aside>
          </div>
        </div>
      </main>
    </ScrollPage>

    <!-- Fixed bottom composer: sends to coordinator and navigates to coordinator chat -->
    <div v-if="o" class="shrink-0 border-t border-border/60 bg-background px-3 py-2.5 page-sm:px-6 page-sm:pb-3.5 page-sm:pt-2.5" data-overview-composer>
      <div class="mx-auto max-w-[1120px]">
        <Composer
          id="home-coordinator-composer"
          class="max-w-[720px] dark:border-border"
          :variant="single ? 'inline' : 'large'"
          :label="`给 ${coordinatorName} 发消息`"
          placeholder="跟统筹说需求，或问进度（发送后进入统筹对话）"
          :hint="`${coordinatorName} 只分派、不改代码`"
          :attachments="attachments"
          :on-send="onSendFromHome"
          :assist="cid ? { pid, cid, scope: 'coordinator' } : undefined"
          :draft-key="draft"
        />
      </div>
    </div>
  </div>
</template>
