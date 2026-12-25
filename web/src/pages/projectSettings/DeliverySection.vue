<script setup lang="ts">
// 流程和交付: this project's enabled workflows (each with a switch, inline FlowCard preview showing its final 交付 step,
// and a「改流程图」button that returns to this exact section), followed by 项目默认 delivery mode, GitHub CI, merge method and branch rules.
import { $t } from "@/i18n";
import { computed, watchEffect } from "vue";
import { useRoute, useRouter } from "vue-router";
import { useRoles, useWorkflows } from "@/api/queries";
import type { FlowView, ProjectView } from "@/api/views";
import { MERGE_POLICY_CHOICES, fallbackFlows, getFlowDelivery, syncFlowDeliveries } from "@/design/settings/state";
import { cn } from "@/lib/utils";
import FlowCard from "@/pages/settings/workflows/FlowCard.vue";
import { checkedFlows, roleChoices, toggleFlow } from "@/pages/settings/workflows/flow";
import Divider from "./Divider.vue";
import Heading from "./Heading.vue";
import Row from "./Row.vue";
import { useUpdate } from "./useUpdate";

const props = defineProps<{ project: ProjectView }>();
const route = useRoute();
const router = useRouter();
const update = useUpdate(() => props.project.id);
const roles = useRoles();
const flows = useWorkflows();

const flowList = computed(() => (flows.isError.value ? fallbackFlows : (flows.data.value?.workflows ?? [])));
watchEffect(() => syncFlowDeliveries(flowList.value));

const adjust = computed(() => ({ workflows_enabled: props.project.workflows_enabled ?? [], workflows_disabled: props.project.workflows_disabled ?? [] }));
const checked = computed(() => checkedFlows(flowList.value, adjust.value));
const choices = computed(() => roleChoices(roles.data.value?.roles ?? []));
const tick = (f: FlowView, on: boolean) => update.mutate(toggleFlow(flowList.value, adjust.value, f, on));

async function openFlowEditor(f?: FlowView) {
  const origin = `/projects/${props.project.id}/settings/delivery`;
  if (route.path !== origin) await router.replace(origin);
  await router.push({
    path: "/settings/workflows",
    query: { ...(f ? { flow: f.id, select: "delivery" } : {}), from: origin },
  });
}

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
      流程和交付
      <template #action>
        <button type="button" class="text-[13px] text-brand hover:underline" @click="openFlowEditor()">管理全部流程</button>
      </template>
    </Heading>
    <p class="-mt-1 pb-3 text-[13px] leading-5 text-muted-foreground">
      交付形式写在流程图的最后一步。组长开工时选定流程，任务做完就按那一步的方式交付。
    </p>

    <div v-if="flowList.length" class="flex flex-col gap-2.5 pb-2">
      <div
        v-for="f in flowList"
        :key="f.id"
        :data-flow="f.id"
        :class="
          cn(
            'flex flex-col gap-2.5 rounded-xl border p-3.5 transition-colors',
            checked.includes(f.id) ? 'border-border bg-panel' : 'border-border/70 bg-background/60',
          )
        "
      >
        <div class="flex flex-wrap items-center gap-2.5">
          <el-switch
            :model-value="checked.includes(f.id)"
            :aria-label="f.name"
            class="at-switch-blue"
            @change="(v: string | number | boolean) => tick(f, Boolean(v))"
          />
          <span class="text-[14px] font-semibold">{{ f.name }}</span>
          <span v-if="!f.enabled_by_default" class="rounded bg-amber-500/15 px-1.5 py-0.5 text-[11px] font-medium text-amber-700 dark:text-amber-300">{{ $t("需手动启用") }}</span>
          <span v-else class="text-xs text-muted-foreground">默认启用</span>
          <el-button size="small" class="ml-auto" :data-edit-flow="f.id" @click="openFlowEditor(f)">改流程图</el-button>
        </div>
        <div :class="cn(!checked.includes(f.id) && 'opacity-55')">
          <FlowCard :flow="f" :roles="choices" :delivery="getFlowDelivery(f)" bare :notes="false" />
        </div>
      </div>
      <span class="text-xs text-muted-foreground">
        {{ checked.length ? `当前启用了 ${checked.length} 个流程；未启用流程的任务按下面的“项目默认”交付。` : "当前没有启用流程，任务按下面的“项目默认”交付。" }}
      </span>
    </div>
    <p v-else class="rounded-xl border border-dashed px-4 py-5 text-center text-[13px] text-muted-foreground">
      还没有工作流程，点右上角“管理全部流程”新建一个。
    </p>

    <Divider />

    <div class="flex flex-col gap-2 py-2" role="radiogroup" aria-label="项目默认的交付方式">
      <div class="flex flex-col gap-0.5">
        <span class="font-medium">项目默认</span>
        <span class="text-[13px] leading-5 text-muted-foreground">没选流程，或流程图最后一步写着“跟随项目默认”时，按这里的方式交付。</span>
      </div>
      <div class="grid gap-2 sm:grid-cols-3">
        <button
          v-for="m in MERGE_POLICY_CHOICES"
          :key="m.value"
          type="button"
          role="radio"
          :aria-checked="project.merge_policy === m.value"
          :data-merge-policy="m.value"
          :class="
            cn(
              'flex items-start gap-2.5 rounded-xl border p-3 text-left text-[13px] transition-colors',
              project.merge_policy === m.value ? 'border-foreground bg-background' : 'border-border bg-panel hover:bg-raised',
            )
          "
          @click="project.merge_policy !== m.value && update.mutate({ merge_policy: m.value })"
        >
          <span
            :class="
              cn(
                'mt-0.5 flex size-4 shrink-0 items-center justify-center rounded-full border',
                project.merge_policy === m.value ? 'border-foreground bg-foreground' : 'border-muted-foreground/50',
              )
            "
          >
            <span v-if="project.merge_policy === m.value" class="size-1.5 rounded-full bg-background" />
          </span>
          <span class="flex min-w-0 flex-1 flex-col gap-0.5">
            <span class="font-medium leading-5">{{ m.label }}</span>
            <span class="text-xs leading-4 text-muted-foreground">{{ m.hint }}</span>
          </span>
        </button>
      </div>
    </div>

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
