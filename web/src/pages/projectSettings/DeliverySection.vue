<script setup lang="ts">
// 流程和交付: the flows this project's leads follow (a switch each, the chart drawn small with its delivery step, 改流程图
// opens the editor and comes back here), the project's default delivery, GitHub CI, the merge method and branches.
import { computed } from "vue";
import { useRouter } from "vue-router";
import { useRoles, useWorkflows } from "@/api/queries";
import type { FlowView, ProjectView } from "@/api/views";
import Loading from "@/components/common/Loading.vue";
import RadioCards from "@/components/common/RadioCards.vue";
import { $t } from "@/i18n";
import { MERGE_POLICIES } from "@/lib/delivery";
import { settingsPath } from "@/lib/projectSettings";
import { cn } from "@/lib/utils";
import FlowCard from "@/pages/settings/workflows/FlowCard.vue";
import { checkedFlows, roleChoices, toggleFlow } from "@/pages/settings/workflows/flow";
import Divider from "./Divider.vue";
import Heading from "./Heading.vue";
import Row from "./Row.vue";
import { useUpdate } from "./useUpdate";

const props = defineProps<{ project: ProjectView }>();
const router = useRouter();
const update = useUpdate(() => props.project.id);
const roles = useRoles();
const flows = useWorkflows();
const list = computed(() => flows.data.value?.workflows ?? []);
const adjust = computed(() => ({ workflows_enabled: props.project.workflows_enabled ?? [], workflows_disabled: props.project.workflows_disabled ?? [] }));
const checked = computed(() => checkedFlows(list.value, adjust.value));
const choices = computed(() => roleChoices(roles.data.value?.roles ?? []));
const tick = (f: FlowView, on: boolean) => update.mutate(toggleFlow(list.value, adjust.value, f, on));

const openEditor = (f?: FlowView) =>
  void router.push({ path: "/settings/workflows", query: { ...(f ? { flow: f.id, select: "delivery" } : {}), from: settingsPath(props.project.id, "delivery") } });

const CI_MODE: { value: ProjectView["delivery"]["ci"]["mode"]; label: string }[] = [
  { value: "checks", label: $t("等 CI 通过") },
  { value: "background", label: $t("后台兜底") },
  { value: "off", label: $t("不看 CI") },
];
const MERGE = [
  { value: "squash", label: "squash" },
  { value: "merge", label: "merge commit" },
  { value: "rebase", label: "rebase" },
];
</script>

<template>
  <div class="flex flex-col">
    <Heading>
      {{ $t("流程和交付") }}
      <template #action>
        <button type="button" class="text-[13px] text-brand hover:underline" data-all-flows @click="openEditor()">{{ $t("管理全部流程") }}</button>
      </template>
    </Heading>
    <p class="-mt-1 pb-3 text-[13px] leading-5 text-muted-foreground">{{ $t("交付形式写在流程图的最后一步。组长开工时选定流程，任务做完就按那一步的方式交付。改了启用的流程以后，新开的组长会话按新流程。") }}</p>

    <Loading v-if="flows.isLoading.value" />
    <div v-else-if="list.length" class="flex flex-col gap-2.5 pb-2">
      <div v-for="f in list" :key="f.id" :data-flow="f.id" :class="cn('flex flex-col gap-2.5 rounded-xl border p-3.5 transition-colors', checked.includes(f.id) ? 'bg-panel' : 'bg-background/60')">
        <div class="flex flex-wrap items-center gap-2.5">
          <el-switch :model-value="checked.includes(f.id)" :aria-label="f.name" class="at-switch-blue" @change="(v: string | number | boolean) => tick(f, Boolean(v))" />
          <span class="text-[14px] font-semibold">{{ f.name }}</span>
          <span v-if="f.enabled_by_default" class="text-xs text-muted-foreground">{{ $t("默认启用") }}</span>
          <span v-else class="rounded bg-amber-500/15 px-1.5 py-0.5 text-[11px] font-medium text-amber-700 dark:text-amber-300">{{ $t("需手动启用") }}</span>
          <el-button size="small" class="ml-auto" :data-edit-flow="f.id" @click="openEditor(f)">{{ $t("改流程图") }}</el-button>
        </div>
        <FlowCard :flow="f" :roles="choices" bare :notes="false" :class="!checked.includes(f.id) && 'opacity-55'" />
      </div>
      <span class="text-xs text-muted-foreground">{{
        checked.length ? $t("当前启用了 {n} 个流程；没选流程的任务按下面的“项目默认”交付。", { n: checked.length }) : $t("当前没有启用流程，组长自己拆分工作，按下面的“项目默认”交付。")
      }}</span>
    </div>
    <p v-else class="rounded-xl border border-dashed px-4 py-5 text-center text-[13px] text-muted-foreground">{{ $t("还没有工作流程，点右上角“管理全部流程”新建一个。") }}</p>

    <Divider />
    <div class="flex flex-col gap-2 py-2">
      <div class="flex flex-col gap-0.5">
        <span class="font-medium">{{ $t("项目默认") }}</span>
        <span class="text-[13px] leading-5 text-muted-foreground">{{ $t("没选流程，或流程图最后一步是“跟随项目默认”时，按这里的方式交付。检查没过都会交回员工修。") }}</span>
      </div>
      <RadioCards class="grid-cols-[repeat(auto-fit,minmax(180px,1fr))]" :options="MERGE_POLICIES" :value="project.merge_policy" :label="$t('项目默认的交付方式')" @change="(merge_policy) => update.mutate({ merge_policy })" />
    </div>

    <Row
      :title="$t('GitHub CI')"
      :desc="$t('等 CI 通过：合并队列和 PR 都等检查全绿。后台兜底：不等 CI，失败时通知组长（任务结束后通知统筹）。不看 CI：完全不读检查。')"
    >
      <el-select
        :model-value="project.delivery.ci.mode"
        :aria-label="$t('GitHub CI')"
        class="at-select-36 at-raised !w-36"
        @update:model-value="(v: ProjectView['delivery']['ci']['mode']) => update.mutate({ delivery: { ci: { mode: v } } })"
      >
        <el-option v-for="m in CI_MODE" :key="m.value" :value="m.value" :label="m.label" />
      </el-select>
    </Row>
    <Row :title="$t('合并方式')" :desc="$t('任务 PR 合并到基准分支时用。')">
      <el-select
        :model-value="project.delivery.merge_method"
        :aria-label="$t('合并方式')"
        class="at-select-36 at-raised !w-36"
        @update:model-value="(v: 'squash' | 'merge' | 'rebase') => update.mutate({ delivery: { merge_method: v } })"
      >
        <el-option v-for="m in MERGE" :key="m.value" :value="m.value" :label="m.label" />
      </el-select>
    </Row>
    <span class="pb-1 pt-4 text-[13px] text-muted-foreground">{{ $t("分支") }}</span>
    <Row :title="$t('任务分支命名')" :desc="$t('每个有改动的仓库各开一条任务分支，成员分支挂在它下面。')">
      <span class="font-mono text-[13px] text-muted-foreground">thread/{{ "{" + $t("编号") + "}" }}-{{ "{" + $t("标题") + "}" }}</span>
    </Row>
    <Row :title="$t('任务结束后')" :desc="$t('有未推送改动时保留并提醒。')">
      <span class="text-[13px] text-muted-foreground">{{ $t("清理工作目录") }}</span>
    </Row>
  </div>
</template>
