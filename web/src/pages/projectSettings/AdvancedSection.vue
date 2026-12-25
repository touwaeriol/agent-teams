<script setup lang="ts">
// 高级: approvals (only when some role asks), ask notifications, how threads with PRs end (merge_policy),
// workflow edits, merge method,
// and how thread branches are named and cleaned up (fixed by the platform, shown for reference).
import { $t } from "@/i18n";
import { computed } from "vue";
import { RouterLink } from "vue-router";
import { useRoles, useWorkflows } from "@/api/queries";
import type { FlowView, ProjectView } from "@/api/views";
import { usesAsk } from "@/lib/roles";
import FlowCard from "@/pages/settings/workflows/FlowCard.vue";
import { checkedFlows, roleChoices, toggleFlow } from "@/pages/settings/workflows/flow";
import ApprovalRows from "./ApprovalRows.vue";
import Heading from "./Heading.vue";
import Row from "./Row.vue";
import SwitchRow from "./SwitchRow.vue";
import { useUpdate } from "./useUpdate";

const props = defineProps<{ project: ProjectView }>();
const update = useUpdate(() => props.project.id);
const roles = useRoles();
const ask = computed(() => usesAsk(roles.data.value?.roles ?? []));
const flows = useWorkflows();
const flowList = computed(() => flows.data.value?.workflows ?? []);
const adjust = computed(() => ({ workflows_enabled: props.project.workflows_enabled ?? [], workflows_disabled: props.project.workflows_disabled ?? [] }));
const checked = computed(() => checkedFlows(flowList.value, adjust.value));
const choices = computed(() => roleChoices(roles.data.value?.roles ?? []));
const tick = (f: FlowView, on: boolean) => update.mutate(toggleFlow(flowList.value, adjust.value, f, on));
const POLICY: { value: ProjectView["merge_policy"]; label: string }[] = [
  { value: "pr", label: $t("提交 PR 即完成") },
  { value: "auto", label: $t("检查通过后自动合并") },
  { value: "manual", label: $t("等我验收") },
];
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
    <Heading>{{ $t("高级") }}</Heading>
    <Row :title="$t('工作流程')" :desc="$t('勾选这个项目的组长要参考的流程。默认启用的流程已经勾上，可以取消；默认禁用的流程要在这里手动勾上。改了以后，新开的组长会话按新流程。')">
      <RouterLink to="/settings/workflows" class="text-[13px] text-brand hover:underline">{{ $t("编辑流程") }}</RouterLink>
    </Row>
    <div v-if="flowList.length" class="flex flex-col gap-1.5 pb-3">
      <div class="grid gap-2 sm:grid-cols-2">
        <el-popover v-for="f in flowList" :key="f.id" trigger="hover" placement="bottom-start" :width="'auto'" :show-after="150" popper-class="!max-w-[min(820px,90vw)] !rounded-xl">
          <template #reference>
            <label
              :data-flow="f.id"
              :class="[
                'flex cursor-pointer items-center gap-2 rounded-lg border px-3 py-2 text-[13px] transition-colors',
                checked.includes(f.id) ? 'border-foreground bg-background' : 'border-border bg-panel',
              ]"
            >
              <el-checkbox :model-value="checked.includes(f.id)" :aria-label="f.name" @update:model-value="(v: boolean | string | number) => tick(f, !!v)" />
              <span class="flex min-w-0 flex-1 flex-col">
                <span class="truncate font-medium">{{ f.name }}<span class="ml-1.5 text-xs font-normal text-muted-foreground">{{ $t("{n} 步", { n: (f.steps ?? []).length }) }}</span></span>
                <span v-if="f.enabled_by_default" class="text-xs text-muted-foreground">{{ $t("默认启用，可取消") }}</span>
                <span v-else class="text-xs font-medium text-amber-700 dark:text-amber-300">{{ $t("需手动启用") }}</span>
              </span>
            </label>
          </template>
          <FlowCard :flow="f" :roles="choices" />
        </el-popover>
      </div>
      <span class="text-xs text-muted-foreground">{{
        checked.length ? $t("现在：启用了 {n} 个流程，鼠标放到流程上看步骤", { n: checked.length }) : $t("现在：没有启用流程，组长自己拆")
      }}</span>
    </div>
    <span v-else class="pb-3 text-[13px] text-muted-foreground">{{ $t("还没有流程，去“编辑流程”新建一个。") }}</span>
    <span class="pb-1 text-[13px] text-muted-foreground">{{ $t("审批与交付") }}</span>
    <span v-if="!ask" class="pb-2 text-xs leading-[18px] text-muted-foreground">{{ $t("成员都是“直接执行”，不会弹权限确认。有岗位改成“逐条问”时，这里才有组长判断时限等审批设置。") }}</span>
    <ApprovalRows v-else :project="project" />
    <SwitchRow
      :title="$t('成员提问时通知我')"
      :desc="$t('员工提问或请求审批时给你发通知（含手机和桌面推送）。关掉后不再通知，卡片照样在待处理里等你。')"
      :checked="project.delivery.notify_on_ask"
      @change="(v: boolean) => update.mutate({ delivery: { notify_on_ask: v } })"
    />
    <Row :title="$t('讨论串开出 PR 后')" :desc="$t('提交 PR 即完成：检查通过就结束，PR 留给你在 GitHub 上合并。自动合并：检查通过后直接合并进基准分支。等我验收：停在待验收，你点了才合并。检查没过都会交回员工修。')">
      <el-select
        :model-value="project.merge_policy"
        :aria-label="$t('讨论串开出 PR 后')"
        class="at-select-36 at-raised !w-44"
        @update:model-value="(v: ProjectView['merge_policy']) => update.mutate({ merge_policy: v })"
      >
        <el-option v-for="m in POLICY" :key="m.value" :value="m.value" :label="m.label" />
      </el-select>
    </Row>
    <Row
      :title="$t('GitHub CI')"
      :desc="$t('等 CI 通过：合并队列和 PR 都等检查全绿。后台兜底：不等 CI，失败时通知组长（讨论串结束后通知统筹）。不看 CI：完全不读检查。')"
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
    <Row :title="$t('合并方式')" :desc="$t('讨论串 PR 合并到基准分支时用。')">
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
    <Row :title="$t('讨论串分支命名')" :desc="$t('每个有改动的仓库各开一条讨论串分支，成员分支挂在它下面。')">
      <span class="font-mono text-[13px] text-muted-foreground">thread/{{ "{" + $t("编号") + "}" }}-{{ "{" + $t("标题") + "}" }}</span>
    </Row>
    <Row :title="$t('讨论串结束后')" :desc="$t('有未推送改动时保留并提醒。')">
      <span class="text-[13px] text-muted-foreground">{{ $t("清理工作目录") }}</span>
    </Row>
  </div>
</template>
