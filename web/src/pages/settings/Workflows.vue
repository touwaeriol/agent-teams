<script setup lang="ts">
// 工作流程: the user's flow charts (先开发、再测试、再审查…), new ones from the built-in templates. A step may
// suggest a role (else the lead picks who does it);
// a project's thread leads get the project's flow in their prompt and split tasks by it (a
// reference: the platform does not expand or block tasks). A flow 默认启用 applies to every project
// that does not turn it off; the others only where a project ticks them (project settings → 高级).
import { $t } from "@/i18n";
import { Workflow as FlowIcon } from "lucide-vue-next";
import { computed, ref, watch } from "vue";
import { workflows as flowActions } from "@/api/actions";
import { useAction } from "@/api/mutations";
import { keys, useRoles, useWorkflows } from "@/api/queries";
import type { FlowDraft, FlowView } from "@/api/views";
import ConfirmAction from "@/components/common/ConfirmAction.vue";
import EmptyState from "@/components/common/EmptyState.vue";
import Field from "@/components/common/Field.vue";
import Loading from "@/components/common/Loading.vue";
import ScrollPage from "@/components/shell/ScrollPage.vue";
import { cn } from "@/lib/utils";
import FlowEditor from "./workflows/FlowEditor.vue";
import TemplateDialog from "./workflows/TemplateDialog.vue";
import { blankDraft, draftOf, freeName, looseSteps, roleChoices, unlabeledBranches } from "./workflows/flow";

const list = useWorkflows();
const roles = useRoles();
const flows = computed(() => list.data.value?.workflows ?? []);
const choices = computed(() => roleChoices(roles.data.value?.roles ?? []));
const picking = ref(false);

/** The flow being edited: a saved one (id) or a new one (id null). */
const current = ref<{ id: string | null; draft: FlowDraft } | null>(null);
const dirty = ref(false);

watch(
  flows,
  (fs) => {
    if (current.value || fs.length === 0) return;
    open(fs[0]!);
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
const withoutDefault = ({ enabled_by_default: _, ...rest }: FlowDraft): FlowDraft => rest;
const save = useAction(
  // A saved flow keeps its 默认启用 (the switch saves that on its own); a new one is created with it.
  (c: { id: string | null; draft: FlowDraft }) => (c.id ? flowActions.update(c.id, withoutDefault(c.draft)) : flowActions.create(c.draft)),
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

/** 默认启用 saves at once (the saved flow with only the switch changed); an open draft of it keeps its edits. */
const setDefault = useAction((c: { flow: FlowView; on: boolean }) => flowActions.update(c.flow.id, { ...draftOf(c.flow), enabled_by_default: c.on }), {
  invalidate,
  success: $t("已保存"),
  onSuccess: (saved) => {
    if (current.value?.id === saved.id) current.value = { ...current.value, draft: { ...current.value.draft, enabled_by_default: saved.enabled_by_default } };
  },
});
const savedFlow = computed(() => flows.value.find((f) => f.id === current.value?.id));
/** A saved flow saves its switch at once (disabled until the list has it); a new one only changes the draft. */
function toggleDefault(on: boolean) {
  if (!current.value) return;
  if (!current.value.id) edit({ ...current.value.draft, enabled_by_default: on });
  else if (savedFlow.value) setDefault.mutate({ flow: savedFlow.value, on });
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
      <header class="flex flex-wrap items-start gap-3">
        <div class="flex min-w-0 flex-1 basis-80 flex-col gap-1.5">
          <h1 class="text-2xl font-semibold single:hidden">{{ $t("工作流程") }}</h1>
          <p class="text-sm text-muted-foreground">{{ $t("用流程图写下一件事怎么做：每一步做什么、先后顺序、哪些步骤并行、审查不通过退回到哪里。讨论串的组长拆任务时会参考项目的流程；打开“默认启用”的流程所有项目自动带上，其他的要在 项目设置 → 高级 里手动勾选。") }}</p>
        </div>
        <el-button type="primary" class="h-[38px]" @click="picking = true">{{ $t("新建流程") }}</el-button>
      </header>

      <Loading v-if="list.isLoading.value" />
      <EmptyState v-else-if="flows.length === 0 && !current" :title="$t('还没有工作流程')" :description="$t('从模板新建，或从空白开始。打开“默认启用”的流程所有项目都会带上。')">
        <template #icon><FlowIcon /></template>
        <template #action>
          <div class="flex flex-wrap justify-center gap-2">
            <el-button type="primary" @click="picking = true">{{ $t("从模板新建") }}</el-button>
            <el-button @click="startNew(blankDraft())">{{ $t("从空白开始") }}</el-button>
          </div>
        </template>
      </EmptyState>

      <div v-else class="flex flex-col gap-4">
        <div class="flex flex-wrap gap-2" role="group" :aria-label="$t('我的流程')">
          <div
            v-for="f in flows"
            :key="f.id"
            :class="cn('flex h-9 max-w-full items-center gap-2 rounded-lg border pl-3 pr-2 text-[13px]', current?.id === f.id ? 'border-brand bg-brand/10' : 'bg-panel hover:bg-accent/60')"
          >
            <button type="button" :aria-pressed="current?.id === f.id" :class="cn('flex min-w-0 items-center gap-1.5', current?.id === f.id && 'font-medium')" @click="open(f)">
              <span class="truncate">{{ f.name }}</span><span class="shrink-0 text-xs font-normal text-muted-foreground">{{ $t("{n} 步", { n: (f.steps ?? []).length }) }}</span>
            </button>
            <el-switch
              size="small"
              :model-value="f.enabled_by_default"
              :aria-label="$t('{name} 默认启用', { name: f.name })"
              :disabled="setDefault.isPending.value"
              @change="(v: boolean | string | number) => setDefault.mutate({ flow: f, on: !!v })"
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
                  :disabled="setDefault.isPending.value || (!!current.id && !savedFlow)"
                  @change="(v: boolean | string | number) => toggleDefault(!!v)"
                />
                {{ $t("默认启用") }}
              </label>
            </div>
            <p class="text-[13px] text-muted-foreground">{{ $t("开：所有项目自动启用这个流程。关：项目不会自动带上，要到 项目设置 → 高级 里手动勾选。") }}</p>
          </div>
          <div class="grid gap-3 sm:grid-cols-[minmax(0,280px)_minmax(0,1fr)] sm:items-end">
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

          <FlowEditor :key="current.id ?? 'new'" :model-value="current.draft" :roles="choices" :team="roles.data.value?.roles ?? []" @update:model-value="edit" />

          <p v-if="loose.length" class="text-[13px] text-amber-700 dark:text-amber-300">{{ $t("这些步骤还没连线：{loose}。组长会把它们当作和别的步骤无关、可以单独做的事。", { loose: loose.join("、") }) }}</p>

          <p v-if="unlabeled" class="text-[13px] text-destructive">{{ $t("有 {unlabeled} 条条件分支还没写条件，写上才能保存。", { unlabeled }) }}</p>

          <div class="flex flex-wrap items-center justify-end gap-2">
            <ConfirmAction
              v-if="current.id"
              :title="$t('删除流程 {name}？', { name: current.draft.name })"
              :description="$t('所有项目都会去掉这个流程；已经在做的讨论串下次开会话时生效。')"
              @confirm="remove.mutate(current!.id!)"
            />
            <el-button v-if="dirty && savedFlow" @click="open(savedFlow)">{{ $t("放弃修改") }}</el-button>
            <el-button v-if="!current.id" @click="current = null; flows[0] && open(flows[0])">{{ $t("取消") }}</el-button>
            <el-button type="primary" :loading="save.isPending.value" :disabled="!dirty || unlabeled > 0" @click="save.mutate(current!)">{{ $t("保存") }}</el-button>
          </div>
        </template>
      </div>
    </div>
    <TemplateDialog v-model:open="picking" :flows="flows" @use="startNew" @blank="startNew(blankDraft())" @added="onAdded" />
  </main>
  </ScrollPage>
</template>
