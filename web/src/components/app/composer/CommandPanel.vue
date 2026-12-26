<script setup lang="ts">
import { $t } from "@/i18n";
/** The answer to a platform command, shown at the top of the message box: /effort, /status, /context, /skills. */
import { useQuery } from "@tanstack/vue-query";
import { X } from "lucide-vue-next";
import { computed } from "vue";
import { conversations } from "@/api/actions";
import { client, unwrap } from "@/api/client";
import { useAction } from "@/api/mutations";
import { keys, useConversationModel, useCoordinator, useOverview } from "@/api/queries";
import type { OverviewView } from "@/api/views";
import Spinner from "@/components/common/Spinner.vue";
import { effortBody, stateEfforts, type Effort, type ModelState } from "@/lib/modelSwitch";
import { runtimeSpec } from "@/lib/runtimes";
import { cn } from "@/lib/utils";
import { contextRows, statusSummary } from "./panels";
import type { ComposerAssist, Panel } from "./useComposerAssist";
import { personName } from "@/lib/people";

const props = defineProps<{ assist: ComposerAssist; panel: Panel; pid: string; cid: string }>();
// /effort: the lead's effort, kept on the thread with its agent pick (PUT /model, #151).
const model = useConversationModel(() => (props.panel === "effort" ? props.cid : ""));
const overview = useOverview(() => (props.panel === "status" ? props.pid : ""));
const coordinator = useCoordinator(() => (props.panel === "status" ? props.pid : ""));
const context = useQuery({
  queryKey: computed(() => ["c", props.cid, "context"]),
  queryFn: () => unwrap(client.GET("/api/conversations/{cid}/context", { params: { path: { cid: props.cid } } })),
  enabled: computed(() => props.panel === "context" && Boolean(props.cid)),
});
const setEffort = useAction((effort: Effort) => conversations.setModel(props.cid, effortBody(model.data.value as ModelState, effort)), {
  invalidate: () => [keys.conversationModel(props.cid)],
  success: $t("已保存，下一轮起生效"),
});

const TITLES: Record<Panel, string> = { effort: $t("思考强度"), status: $t("状态"), context: $t("上下文"), skills: $t("技能") };
const effort = computed(() => model.data.value?.effort ?? "");
const efforts = computed(() => (model.data.value ? stateEfforts(model.data.value as ModelState) : []));
const status = computed(() => (overview.data.value ? statusSummary(overview.data.value as unknown as OverviewView, coordinator.data.value) : null));
const rows = computed(() => (context.data.value ? contextRows(context.data.value) : []));
const skills = computed(() => {
  const d = props.assist.commands.data.value;
  return d ? { ...d, commands: d.commands ?? [] } : undefined;
});
const loading = computed(
  () => ({ effort: model.isLoading, status: overview.isLoading, context: context.isLoading, skills: props.assist.commands.isLoading })[props.panel].value,
);
</script>

<template>
  <section class="mx-3 mt-3 rounded-xl border bg-background p-3 text-[13px]" :aria-label="TITLES[panel]" data-testid="command-panel">
    <header class="mb-2 flex items-center justify-between">
      <span class="font-medium">/{{ panel }} · {{ TITLES[panel] }}</span>
      <button type="button" :aria-label="$t('关闭')" class="flex size-6 items-center justify-center rounded-md text-muted-foreground hover:bg-raised" @click="assist.closePanel()">
        <X class="size-3.5" />
      </button>
    </header>
    <Spinner v-if="loading" class="size-4" />
    <template v-else-if="panel === 'effort'">
      <p class="mb-2 text-xs text-muted-foreground">{{ $t("本任务组长的思考强度，一直有效，直到再改。") }}</p>
      <p v-if="!efforts.length" class="text-[13px] text-muted-foreground">{{ $t("这个方案的运行时不支持设置思考强度。") }}</p>
      <div v-else class="flex flex-wrap gap-1.5">
        <button
          v-for="e in efforts"
          :key="e.value"
          type="button"
          :class="cn('rounded-lg border px-3 py-1.5 text-[13px] hover:bg-raised', e.value === effort && 'border-foreground/40 bg-raised font-medium')"
          @click="e.value === effort || setEffort.mutate(e.value)"
        >
          {{ e.label }}
        </button>
      </div>
    </template>
    <template v-else-if="panel === 'status' && status">
      <dl class="grid grid-cols-3 gap-2 text-center">
        <div class="rounded-lg bg-raised py-2"><dt class="text-xs text-muted-foreground">{{ $t("进行中的任务") }}</dt><dd class="text-base font-medium">{{ status.activeThreads }}</dd></div>
        <div class="rounded-lg bg-raised py-2"><dt class="text-xs text-muted-foreground">{{ $t("待你处理") }}</dt><dd class="text-base font-medium">{{ status.cards + status.reviews }}</dd></div>
        <div class="rounded-lg bg-raised py-2"><dt class="text-xs text-muted-foreground">{{ $t("节点在线") }}</dt><dd class="text-base font-medium">{{ status.nodesOnline }}/{{ status.nodesTotal }}</dd></div>
      </dl>
      <ul v-if="status.busy.length" class="mt-2 flex flex-col gap-1">
        <li v-for="b in status.busy" :key="b.where + b.name" class="flex gap-2 truncate">
          <span class="font-medium">{{ b.name }}</span><span class="text-muted-foreground">{{ b.where }}</span><span class="truncate">{{ b.doing }}</span>
        </li>
      </ul>
      <p v-else class="mt-2 text-muted-foreground">{{ $t("现在没有人在忙。") }}</p>
      <p v-if="status.cards || status.reviews" class="mt-1 text-xs text-muted-foreground">{{ $t("卡片 {cards} 张，待验收 {reviews} 个。", { cards: status.cards, reviews: status.reviews }) }}</p>
    </template>
    <dl v-else-if="panel === 'context'" class="grid grid-cols-[auto_1fr] gap-x-4 gap-y-1">
      <template v-for="[k, v] in rows" :key="k">
        <dt class="text-muted-foreground">{{ k }}</dt>
        <dd>{{ v }}</dd>
      </template>
    </dl>
    <template v-else-if="panel === 'skills' && skills">
      <template v-if="(skills.custom ?? []).length">
        <p class="mb-1.5 text-xs text-muted-foreground">{{ $t("自定义命令（在团队岗位里配置），输入 /名字 使用。") }}</p>
        <ul class="mb-2.5 flex flex-col gap-1">
          <li v-for="c in skills.custom ?? []" :key="c.name" class="flex gap-2">
            <span class="shrink-0 font-mono">/{{ c.name }}</span>
            <span class="truncate text-muted-foreground">{{ c.description || (c.mode === "passthrough" ? $t("透传给 Claude Code") : $t("提示词模板")) }}{{ c.source === "platform" ? $t(" · 平台内置") : "" }}</span>
          </li>
        </ul>
      </template>
      <p v-if="!runtimeSpec(skills.runtime).slashCommands" class="text-muted-foreground">{{ $t("{label} 员工没有斜杠技能。", { label: runtimeSpec(skills.runtime).label }) }}</p>
      <p v-else-if="skills.commands.length === 0" class="text-muted-foreground">
        {{ $t("{employee} 的岗位没有配置技能。", { employee: personName(skills.employee) }) }}
      </p>
      <template v-else>
        <p class="mb-1.5 text-xs text-muted-foreground">
          {{ skills.from === "session" ? $t("当前会话加载的") : $t("岗位配置的（会话打开后以会话为准）") }}{{ $t("，输入 /名字 让 {employee} 使用。", { employee: personName(skills.employee) }) }}
        </p>
        <ul class="flex flex-col gap-1">
          <li v-for="c in skills.commands" :key="c.name" class="flex gap-2">
            <span class="shrink-0 font-mono">/{{ c.name }}</span>
            <span class="truncate text-muted-foreground">{{ c.description || (c.source === "plugin" ? $t("命令") : $t("技能")) }}</span>
          </li>
        </ul>
      </template>
    </template>
  </section>
</template>
