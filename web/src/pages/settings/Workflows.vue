<script setup lang="ts">
// 工作流程: the user's flow charts (先开发、再测试、再审查…), new ones from the built-in templates. A step may
// suggest a role (else the lead picks who does it);
// a project's thread leads get the project's flow in their prompt and split tasks by it (a
// reference: the platform does not expand or block tasks). A flow 默认启用 applies to every project
// that does not turn it off; the others only where a project ticks them. The flow's delivery is its last step, if it has one, which the
// platform carries out. Opened from 项目设置 → 流程和交付 (?from=, ?flow=<id>&select=delivery) it goes back there.
import { $t } from "@/i18n";
import { Workflow as FlowIcon } from "lucide-vue-next";
import { computed, ref, watch } from "vue";
import { useRoute } from "vue-router";
import { workflows as flowActions } from "@/api/actions";
import { useAction } from "@/api/mutations";
import { keys, useRoles, useWorkflowTemplates, useWorkflows } from "@/api/queries";
import type { FlowDraft, FlowEnd, FlowView } from "@/api/views";
import ConfirmAction from "@/components/common/ConfirmAction.vue";
import EmptyState from "@/components/common/EmptyState.vue";
import Field from "@/components/common/Field.vue";
import Loading from "@/components/common/Loading.vue";
import ScrollPage from "@/components/shell/ScrollPage.vue";
import { deliveryLabel } from "@/lib/delivery";
import { cn } from "@/lib/utils";
import BackToSettings from "@/pages/projectSettings/BackToSettings.vue";
import { useLeaveGuard } from "./team/leaveGuard";
import FlowEditor from "./workflows/FlowEditor.vue";
import TemplateDialog from "./workflows/TemplateDialog.vue";
import { BOX_TONE, blankDraft, draftOf, freeName, looseSteps, roleChoices, unlabeledBranches } from "./workflows/flow";

const route = useRoute();
const list = useWorkflows();
const roles = useRoles();
const templates = useWorkflowTemplates();
const flows = computed(() => list.data.value?.workflows ?? []);
const choices = computed(() => roleChoices(roles.data.value?.roles ?? []));
const picking = ref(false);
/** Without a delivery, where the server knows such flows: it then says so in every template. An older one refuses the field. */
async function startBlank() {
  await templates.suspense();
  startNew(blankDraft((templates.data.value?.templates ?? []).some((t) => t.no_delivery !== undefined)));
}

/** The flow being edited: a saved one (id) or a new one (id null). */
const current = ref<{ id: string | null; draft: FlowDraft } | null>(null);
const dirty = ref(false);
const { asking, leave } = useLeaveGuard(dirty);

watch(
  flows,
  (fs) => {
    if (current.value || fs.length === 0) return;
    open(fs.find((f) => f.id === route.query.flow) ?? fs[0]!);
  },
  { immediate: true },
);

function open(f: FlowView) {
  current.value = { id: f.id, draft: draftOf(f) };
  dirty.value = false;
}

function startNew(draft: FlowDraft) {
  current.value = { id: null, draft: { enabled_by_default: true, ...(JSON.parse(JSON.stringify(draft)) as FlowDraft), name: freeName(draft.name, flows.value) } };
  dirty.value = true;
}

function edit(d: FlowDraft) {
  if (!current.value) return;
  current.value = { ...current.value, draft: d };
  dirty.value = true;
}

const invalidate = [keys.workflows];
/** What a saved flow saves at once, apart from the draft. */
type Setting = Pick<FlowDraft, "enabled_by_default"> & FlowEnd;
const withoutSettings = ({ enabled_by_default: _, delivery: __, ci: ___, no_delivery: ____, ...rest }: FlowDraft): FlowDraft => rest;
const save = useAction(
  // A saved flow keeps its 默认启用, delivery and CI (they save on their own); a new one is created with them.
  (c: { id: string | null; draft: FlowDraft }) => (c.id ? flowActions.update(c.id, withoutSettings(c.draft)) : flowActions.create(c.draft)),
  {
    invalidate,
    success: $t("流程已保存"),
    onSuccess: (saved) => {
      current.value = { id: saved.id, draft: draftOf(saved) };
      dirty.value = false;
    },
  },
);
const remove = useAction((id: string) => flowActions.remove(id), {
  invalidate,
  success: $t("流程已删除"),
  onSuccess: (_, id) => {
    current.value = null;
    const next = flows.value.find((f) => f.id !== id);
    if (next) open(next);
  },
});

/** 默认启用, the delivery and CI save at once, each alone (what is left out stays, so two quick changes both hold); an open draft of the flow keeps its edits. */
const saveSetting = useAction((c: { flow: FlowView; set: Setting }) => flowActions.update(c.flow.id, { ...withoutSettings(draftOf(c.flow)), ...c.set }), {
  invalidate,
  success: $t("已保存"),
  onSuccess: (saved, { set }) => {
    if (current.value?.id === saved.id) current.value = { ...current.value, draft: { ...current.value.draft, ...set } };
  },
});
const savedFlow = computed(() => flows.value.find((f) => f.id === current.value?.id));
/** A saved flow saves it at once (disabled until the list has it); a new one only changes the draft. */
function change(set: Setting) {
  if (!current.value) return;
  if (!current.value.id) edit({ ...current.value.draft, ...set });
  else if (savedFlow.value) saveSetting.mutate({ flow: savedFlow.value, set });
}

/** After 一次添加全部: open the first new flow, unless that would drop unsaved edits (the toast tells what was added). */
function onAdded(added: FlowView[]) {
  if (!dirty.value && added[0]) open(added[0]);
}

const loose = computed(() => (current.value ? looseSteps(current.value.draft) : []));
const unlabeled = computed(() => (current.value ? unlabeledBranches(current.value.draft) : 0));
</script>

<template>
  <ScrollPage :title="$t('工作流程')">
  <main class="at-settings px-4 pb-14 pt-4 sm:px-8 sm:pt-8">
    <div class="flex w-full flex-col gap-5">
      <BackToSettings />
      <header class="flex flex-wrap items-start gap-3">
        <div class="flex min-w-0 flex-1 basis-80 flex-col gap-1.5">
          <h1 class="text-2xl font-semibold single:hidden">{{ $t("工作流程") }}</h1>
          <p class="text-sm text-muted-foreground">{{ $t("用流程图写下一类事怎么做，步骤给组长拆分工作时参考。最后可以加一步“交付”，决定怎么交付、由谁合并；不加就是做完就结束。打开“默认启用”的流程所有项目自动带上，其他的在“项目设置 → 流程和交付”里手动打开。") }}</p>
        </div>
        <el-button type="primary" class="h-[38px]" @click="picking = true">{{ $t("新建流程") }}</el-button>
      </header>

      <Loading v-if="list.isLoading.value" />
      <EmptyState v-else-if="flows.length === 0 && !current" :title="$t('还没有工作流程')" :description="$t('从模板新建，或从空白开始。打开“默认启用”的流程所有项目都会带上。')">
        <template #icon><FlowIcon /></template>
        <template #action>
          <div class="flex flex-wrap justify-center gap-2">
            <el-button type="primary" @click="picking = true">{{ $t("从模板新建") }}</el-button>
            <el-button @click="startBlank">{{ $t("从空白开始") }}</el-button>
          </div>
        </template>
      </EmptyState>

      <div v-else class="flex flex-col gap-4">
        <div class="flex flex-wrap gap-2" role="group" :aria-label="$t('我的流程')">
          <div
            v-for="f in flows"
            :key="f.id"
            :class="cn('flex min-h-9 max-w-full flex-wrap items-center gap-2 rounded-lg border py-1 pl-3 pr-2 text-[13px]', current?.id === f.id ? 'border-foreground bg-background' : 'bg-panel hover:bg-accent/60')"
          >
            <button type="button" :aria-pressed="current?.id === f.id" :class="cn('flex min-w-0 items-center gap-1.5', current?.id === f.id && 'font-medium')" @click="open(f)">
              <span class="truncate">{{ f.name }}</span><span v-if="!f.no_delivery" :class="cn('shrink-0 rounded px-1.5 text-[11px] font-normal leading-[18px]', BOX_TONE.delivery)">{{ deliveryLabel(f.delivery) }}</span>
            </button>
            <el-switch
              size="small"
              :model-value="f.enabled_by_default"
              :aria-label="$t('{name} 默认启用', { name: f.name })"
              :disabled="saveSetting.isPending.value"
              @change="(v: boolean | string | number) => saveSetting.mutate({ flow: f, set: { enabled_by_default: !!v } })"
            />
            <span class="text-xs text-muted-foreground">{{ $t("默认启用") }}</span>
          </div>
          <span v-if="current && !current.id" class="flex h-9 items-center rounded-lg border border-dashed border-brand px-3 text-[13px] font-medium">{{ current.draft.name || $t("新流程") }}{{ $t("（未保存）") }}</span>
        </div>

        <template v-if="current">
          <div class="flex flex-col gap-1">
            <div class="flex flex-wrap items-center gap-3">
              <h2 class="text-lg font-semibold">{{ current.draft.name || $t("新流程") }}</h2>
              <label class="flex items-center gap-1.5 text-[13px]">
                <el-switch
                  :model-value="current.draft.enabled_by_default ?? true"
                  :aria-label="$t('默认启用')"
                  :disabled="saveSetting.isPending.value || (!!current.id && !savedFlow)"
                  @change="(v: boolean | string | number) => change({ enabled_by_default: !!v })"
                />
                {{ $t("默认启用") }}
              </label>
            </div>
            <p class="text-[13px] text-muted-foreground">{{ $t("开：所有项目自动启用这个流程。关：项目不会自动带上，要到“项目设置 → 流程和交付”里手动打开。") }}</p>
          </div>
          <div class="grid gap-3 xl:grid-cols-[minmax(0,260px)_minmax(0,1fr)] xl:items-end">
            <Field v-slot="{ id }" :label="$t('流程名称')">
              <el-input :id="id" :model-value="current.draft.name" maxlength="40" @update:model-value="(v: string) => edit({ ...current!.draft, name: v })" />
            </Field>
            <Field v-slot="{ id }" :label="$t('说明（可选）')">
              <el-input
                :id="id"
                :model-value="current.draft.description ?? ''"
                maxlength="2000"
                :placeholder="$t('什么样的事走这个流程')"
                @update:model-value="(v: string) => edit({ ...current!.draft, description: v })"
              />
            </Field>
          </div>

          <FlowEditor :key="current.id ?? 'new'" :model-value="current.draft" :roles="choices" :team="roles.data.value?.roles ?? []" :open-delivery="route.query.select === 'delivery'" @update:model-value="edit" @end="change" />

          <p v-if="loose.length" class="text-[13px] text-amber-700 dark:text-amber-300">{{ $t("这些步骤还没连线：{loose}。组长会把它们当作和别的步骤无关、可以单独做的事。", { loose: loose.join("、") }) }}</p>

          <p v-if="unlabeled" class="text-[13px] text-destructive">{{ $t("有 {unlabeled} 条条件分支还没写条件，写上才能保存。", { unlabeled }) }}</p>

          <div class="flex flex-wrap items-center justify-end gap-2">
            <ConfirmAction
              v-if="current.id"
              :title="$t('删除流程 {name}？', { name: current.draft.name })"
              :description="$t('所有项目都会去掉这个流程；已经在做的任务下次开会话时生效。')"
              @confirm="remove.mutate(current!.id!)"
            />
            <el-button v-if="dirty && savedFlow" @click="open(savedFlow)">{{ $t("放弃修改") }}</el-button>
            <el-button v-if="!current.id" @click="current = null; flows[0] && open(flows[0])">{{ $t("取消") }}</el-button>
            <el-button type="primary" :loading="save.isPending.value" :disabled="!dirty || unlabeled > 0" @click="save.mutate(current!)">{{ $t("保存") }}</el-button>
          </div>
        </template>
      </div>
    </div>
    <TemplateDialog v-model:open="picking" :flows="flows" @use="startNew" @blank="startBlank" @added="onAdded" />
    <ConfirmAction v-model:open="asking" :title="$t('放弃未保存的更改？')" :description="$t('流程的改动还没有保存，离开这个页面就没了。')" :confirm-label="$t('放弃更改')" @confirm="leave" />
  </main>
  </ScrollPage>
</template>
