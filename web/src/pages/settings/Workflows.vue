<script setup lang="ts">
// 工作流程: the user's flow charts, new ones from the built-in templates, and each flow's fixed final「交付」step.
// Opening from 项目设置 → 流程和交付 (?flow=<id>&from=/projects/<pid>/settings/delivery) jumps to that flow, pre-selects
// its「交付」step, and returns back to the exact same project settings section.
import { $t } from "@/i18n";
import { ArrowLeft, Workflow as FlowIcon } from "lucide-vue-next";
import { computed, ref, watch } from "vue";
import { useRoute, useRouter } from "vue-router";
import { workflows as flowActions } from "@/api/actions";
import { useAction } from "@/api/mutations";
import { keys, useProjects, useRoles, useWorkflows } from "@/api/queries";
import type { FlowDraft, FlowView } from "@/api/views";
import ConfirmAction from "@/components/common/ConfirmAction.vue";
import EmptyState from "@/components/common/EmptyState.vue";
import Field from "@/components/common/Field.vue";
import Loading from "@/components/common/Loading.vue";
import ScrollPage from "@/components/shell/ScrollPage.vue";
import { DELIVERY, type Delivery } from "@/design/plan";
import { fallbackFlows, getFlowDelivery, mergePolicyLabel, safeSettingsReturn, setFlowDelivery, syncFlowDeliveries } from "@/design/settings/state";
import { goBackIf } from "@/lib/back";
import { toast } from "@/lib/toast";
import { cn } from "@/lib/utils";
import FlowEditor from "./workflows/FlowEditor.vue";
import TemplateDialog from "./workflows/TemplateDialog.vue";
import { STEP_TONE, blankDraft, draftOf, freeName, looseSteps, roleChoices, unlabeledBranches } from "./workflows/flow";

const route = useRoute();
const router = useRouter();
const list = useWorkflows();
const roles = useRoles();
const projectsQuery = useProjects();
const usingFallback = computed(() => list.isError.value);
const flows = computed(() => (usingFallback.value ? fallbackFlows : (list.data.value?.workflows ?? [])));
const choices = computed(() => roleChoices(roles.data.value?.roles ?? []));
const picking = ref(false);

const returnTo = computed(() => safeSettingsReturn(route.query.from));
const originProject = computed(() => {
  const m = returnTo.value?.match(/^\/projects\/([^/]+)\/settings/);
  if (!m) return undefined;
  return (projectsQuery.data.value ?? []).find((p) => p.id === m[1]);
});
const projectDefaultLabel = computed(() => (originProject.value ? mergePolicyLabel(originProject.value.merge_policy) : ""));
const selectDeliveryOnOpen = computed(() => Boolean(returnTo.value || route.query.select === "delivery"));

function backToSettings() {
  if (!returnTo.value) return;
  goBackIf(router, returnTo.value, (back) => back.path === returnTo.value);
}

/** The flow being edited: a saved one (id) or a new one (id null). */
const current = ref<{ id: string | null; draft: FlowDraft } | null>(null);
const dirty = ref(false);
const draftDelivery = ref<Delivery>("follow");

watch(
  [flows, () => route.query.flow] as const,
  ([fs, q]) => {
    syncFlowDeliveries(fs);
    if (fs.length === 0) return;
    const requested = typeof q === "string" && q ? fs.find((f) => f.id === q || f.name === q) : undefined;
    if (requested && current.value?.id !== requested.id && !dirty.value) {
      open(requested);
      return;
    }
    if (!current.value) open(requested ?? fs[0]!);
  },
  { immediate: true },
);

function open(f: FlowView) {
  current.value = { id: f.id, draft: draftOf(f) };
  draftDelivery.value = getFlowDelivery(f);
  dirty.value = false;
}

function startNew(draft: FlowDraft) {
  const name = freeName(draft.name, flows.value);
  current.value = { id: null, draft: { enabled_by_default: true, ...(JSON.parse(JSON.stringify(draft)) as FlowDraft), name } };
  draftDelivery.value = getFlowDelivery({ name: draft.name });
  dirty.value = true;
}

function edit(d: FlowDraft) {
  if (!current.value) return;
  current.value = { ...current.value, draft: d };
  dirty.value = true;
}

const currentDelivery = computed<Delivery>(() => (current.value?.id ? getFlowDelivery({ id: current.value.id, name: current.value.draft.name }) : draftDelivery.value));

function updateDelivery(v: Delivery) {
  if (!current.value) return;
  draftDelivery.value = v;
  if (current.value.id) {
    setFlowDelivery({ id: current.value.id, name: current.value.draft.name }, v);
    toast.success(`「${current.value.draft.name}」的交付方式已设为「${DELIVERY[v].label}」`);
  } else {
    dirty.value = true;
  }
}

const invalidate = [keys.workflows];
const withoutDefault = ({ enabled_by_default: _, ...rest }: FlowDraft): FlowDraft => rest;
const save = useAction(
  (c: { id: string | null; draft: FlowDraft }): Promise<FlowView> => {
    if (usingFallback.value) {
      const now = new Date().toISOString();
      const normalized = {
        name: c.draft.name,
        description: c.draft.description ?? "",
        steps: c.draft.steps ?? [],
        edges: c.draft.edges ?? [],
      };
      if (c.id) {
        const hit = fallbackFlows.find((x) => x.id === c.id);
        if (hit) Object.assign(hit, normalized, { updated_at: now });
        return Promise.resolve(hit ?? { id: c.id, ...normalized, enabled_by_default: c.draft.enabled_by_default ?? true, created_at: now, updated_at: now });
      }
      const created: FlowView = { id: `wf_${Date.now()}`, ...normalized, enabled_by_default: c.draft.enabled_by_default ?? true, created_at: now, updated_at: now };
      fallbackFlows.push(created);
      return Promise.resolve(created);
    }
    return c.id ? flowActions.update(c.id, withoutDefault(c.draft)) : flowActions.create(c.draft);
  },
  {
    invalidate,
    success: $t("流程已保存"),
    onSuccess: (saved) => {
      setFlowDelivery({ id: saved.id, name: saved.name }, draftDelivery.value);
      current.value = { id: saved.id, draft: draftOf(saved) };
      dirty.value = false;
    },
  },
);
const remove = useAction(
  (id: string) => {
    if (usingFallback.value) {
      const idx = fallbackFlows.findIndex((x) => x.id === id);
      if (idx >= 0) fallbackFlows.splice(idx, 1);
      return Promise.resolve();
    }
    return flowActions.remove(id);
  },
  {
    invalidate,
    success: $t("流程已删除"),
    onSuccess: (_, id) => {
      current.value = null;
      const next = flows.value.find((f) => f.id !== id);
      if (next) open(next);
    },
  },
);

/** 默认启用 saves at once (the saved flow with only the switch changed); an open draft of it keeps its edits. */
const setDefault = useAction(
  (c: { flow: FlowView; on: boolean }) => {
    if (usingFallback.value) {
      const hit = fallbackFlows.find((x) => x.id === c.flow.id);
      if (hit) hit.enabled_by_default = c.on;
      return Promise.resolve(hit ?? { ...c.flow, enabled_by_default: c.on });
    }
    return flowActions.update(c.flow.id, { ...draftOf(c.flow), enabled_by_default: c.on });
  },
  {
    invalidate,
    success: $t("已保存"),
    onSuccess: (saved) => {
      if (current.value?.id === saved.id) current.value = { ...current.value, draft: { ...current.value.draft, enabled_by_default: saved.enabled_by_default } };
    },
  },
);
const savedFlow = computed(() => flows.value.find((f) => f.id === current.value?.id));
function toggleDefault(on: boolean) {
  if (!current.value) return;
  if (!current.value.id) edit({ ...current.value.draft, enabled_by_default: on });
  else if (savedFlow.value) setDefault.mutate({ flow: savedFlow.value, on });
}

function onAdded(added: FlowView[]) {
  syncFlowDeliveries(added);
  if (!dirty.value && added[0]) open(added[0]);
}

const loose = computed(() => (current.value ? looseSteps(current.value.draft) : []));
const unlabeled = computed(() => (current.value ? unlabeledBranches(current.value.draft) : 0));
</script>

<template>
  <ScrollPage :title="$t('工作流程')">
  <main class="at-settings px-4 pb-14 pt-4 sm:px-8 sm:pt-8">
    <div class="flex w-full flex-col gap-5">
      <div v-if="returnTo" class="flex items-center">
        <button
          type="button"
          data-back-project-settings
          class="inline-flex h-8 items-center gap-1.5 rounded-lg px-2.5 text-[13px] font-medium text-muted-foreground transition-colors hover:bg-raised hover:text-foreground"
          @click="backToSettings"
        >
          <ArrowLeft class="size-4" />
          返回项目设置 · 流程和交付
        </button>
      </div>

      <header class="flex flex-wrap items-start gap-3">
        <div class="flex min-w-0 flex-1 basis-80 flex-col gap-1.5">
          <h1 class="text-2xl font-semibold single:hidden">{{ $t("工作流程") }}</h1>
          <p class="text-sm text-muted-foreground">用流程图写下一类事怎么做、最后怎么交付：最后一步“交付”由平台执行，其余步骤给组长拆任务作参考。打开“默认启用”的流程所有项目自动带上，其他的在“项目设置 → 流程和交付”里手动开启。</p>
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
            :class="cn('flex min-h-9 max-w-full flex-wrap items-center gap-2 rounded-lg border py-1 pl-3 pr-2 text-[13px]', current?.id === f.id ? 'border-foreground bg-background' : 'bg-panel hover:bg-accent/60')"
          >
            <button type="button" :aria-pressed="current?.id === f.id" :class="cn('flex min-w-0 items-center gap-1.5', current?.id === f.id && 'font-medium')" @click="open(f)">
              <span class="truncate">{{ f.name }}</span>
              <span :class="cn('shrink-0 rounded px-1.5 text-[11px] font-normal leading-[18px]', STEP_TONE.delivery)">{{ DELIVERY[getFlowDelivery(f)].label }}</span>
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
            <p class="text-[13px] text-muted-foreground">开：所有项目自动启用这个流程。关：项目不会自动带上，要到“项目设置 → 流程和交付”里手动开启。</p>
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

          <FlowEditor
            :key="current.id ?? 'new'"
            :model-value="current.draft"
            :roles="choices"
            :team="roles.data.value?.roles ?? []"
            :delivery="currentDelivery"
            :project-default-label="projectDefaultLabel"
            :initial-select-delivery="selectDeliveryOnOpen"
            @update:model-value="edit"
            @update:delivery="updateDelivery"
          />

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
