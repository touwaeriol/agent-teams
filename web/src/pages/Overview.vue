<script setup lang="ts">
// Project home: the project's threads as cards with filters, and on the side what waits for
// you and project memory. Phones get the three-part bar: ☰ and ‹ (back to the chat) · 项目首页 · pin.
import { $t } from "@/i18n";
import { computed, ref } from "vue";
import { RouterLink, useRoute, useRouter } from "vue-router";
import { errorText, useAction } from "@/api/mutations";
import { keys, useOverview, useRoles } from "@/api/queries";
import EmptyState from "@/components/common/EmptyState.vue";
import Loading from "@/components/common/Loading.vue";
import { ChevronLeft, Pin } from "lucide-vue-next";
import { projects as projectActions } from "@/api/actions";
import MobileTopBar from "@/components/shell/MobileTopBar.vue";
import { ROUND_BUTTON } from "@/components/shell/shell";
import { goBackIf } from "@/lib/back";
import { teamSummary, type Filter } from "./overview/logic";
import MemoryBox from "./overview/MemoryBox.vue";
import ThreadCards from "./overview/ThreadCards.vue";
import WaitingBox from "./overview/WaitingBox.vue";

const route = useRoute();
const router = useRouter();
const pid = computed(() => String(route.params.pid ?? ""));
const overview = useOverview(pid);
const roles = useRoles();
const filter = ref<Filter>("all");
const o = computed(() => overview.data.value);
const repos = computed(() => (o.value?.project.repos?.length ? o.value.project.repos.map((r) => r.repo).join("、") : $t("未关联仓库")));
/** Phones: ‹ back to the project's chat (the previous entry when it is that, else replaced), and pin. */
const back = () => goBackIf(router, `/projects/${pid.value}`, (b) => b.path === `/projects/${pid.value}`);
const pin = useAction((pinned: boolean) => projectActions.update(pid.value, { pinned }), {
  invalidate: () => [keys.projects, keys.project(pid.value), keys.overview(pid.value)],
});
const links = computed(() => [
  { to: `/projects/${pid.value}/settings`, label: $t("项目设置"), primary: false },
  { to: `/projects/${pid.value}/office`, label: $t("办公室"), primary: false },
  { to: `/projects/${pid.value}`, label: $t("和项目统筹说话"), primary: true },
]);
</script>

<template>
  <div class="flex min-h-full flex-col">
    <MobileTopBar class="sticky top-0 z-10">
      <template #left>
        <button type="button" :aria-label="$t('回到项目统筹会话')" :title="$t('回到项目统筹会话')" :class="ROUND_BUTTON" data-overview-back @click="back">
          <ChevronLeft class="size-5" :stroke-width="1.9" />
        </button>
      </template>
      <span class="truncate text-[15px] font-semibold">{{ $t("项目首页") }}</span>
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
      </template>
    </MobileTopBar>
    <EmptyState v-if="overview.error.value" :title="$t('打不开项目首页')" :description="errorText(overview.error.value)" />
    <Loading v-else-if="!o" class="flex-1" />
    <main v-else class="px-4 pb-12 pt-4 sm:px-8 sm:pt-8">
      <div class="mx-auto flex max-w-[1100px] flex-col gap-6">
        <header class="flex flex-wrap items-end justify-between gap-4">
          <div class="flex items-start gap-1">
            <div class="flex flex-col gap-1.5">
              <h1 class="text-2xl font-semibold tracking-tight">{{ o.project.name }}</h1>
              <span class="flex flex-wrap gap-2 text-[13px] text-muted-foreground">
                <span class="font-mono text-foreground">{{ repos }}</span>
                <span>{{ $t("工作方式") }} {{ o.project.work_mode === "worktree" ? "worktree" : $t("独立克隆") }}</span>
                <span v-if="roles.data.value?.roles">{{ $t("团队模板：{roles}", { roles: teamSummary(roles.data.value.roles) }) }}</span>
              </span>
            </div>
          </div>
          <div class="flex gap-2">
            <RouterLink v-for="l in links" :key="l.label" v-slot="{ href, navigate }" :to="l.to" custom>
              <el-button tag="a" :href="href" :type="l.primary ? 'primary' : undefined" class="!ml-0 !h-[38px]" @click="navigate">{{ l.label }}</el-button>
            </RouterLink>
          </div>
        </header>
        <div class="flex flex-wrap items-start gap-5">
          <ThreadCards v-model:filter="filter" :overview="o" />
          <aside class="flex min-w-0 flex-[1_1_300px] flex-col gap-3.5">
            <WaitingBox :pid="pid" :overview="o" />
            <MemoryBox :pid="pid" :overview="o" />
          </aside>
        </div>
      </div>
    </main>
  </div>
</template>
