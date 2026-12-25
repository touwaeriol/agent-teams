<script setup lang="ts">
// 从模板新建: the built-in templates as cards, each with its suggested 默认启用 switch. "用这个模板"
// opens one in the editor (nothing is saved yet); "一次添加全部" creates all of them at once.
import AdaptiveSheet from "@/components/common/AdaptiveSheet.vue";
import { $t } from "@/i18n";
import { computed, ref, watch } from "vue";
import { workflows as flowActions } from "@/api/actions";
import { errorText, useAction } from "@/api/mutations";
import { keys, useWorkflowTemplates } from "@/api/queries";
import type { FlowDraft, FlowTemplate, FlowView } from "@/api/views";
import Loading from "@/components/common/Loading.vue";
import { DEMO_FLOW_DELIVERY } from "@/design/settings/state";
import FlowCard from "./FlowCard.vue";
import { templateDraft } from "./flow";

const props = defineProps<{ flows: FlowView[] }>();
const open = defineModel<boolean>("open", { required: true });
const emit = defineEmits<{ use: [d: FlowDraft]; blank: []; added: [flows: FlowView[]] }>();

const list = useWorkflowTemplates();
const templates = computed(() => list.data.value?.templates ?? []);
/** Each card in the interface language (the preview; the drafts are made when used). */
const cards = computed(() => templates.value.map((t) => ({ key: t.key, view: templateDraft(t, t.enabled_by_default, []), delivery: DEMO_FLOW_DELIVERY[t.key] ?? "follow" })));
/** The 默认启用 switch of each card (template key → on), back to the suggestions on each open. */
const on = ref<Record<string, boolean>>({});
watch([open, templates], () => open.value && (on.value = Object.fromEntries(templates.value.map((t) => [t.key, t.enabled_by_default]))), { immediate: true });

const draft = (t: FlowTemplate) => templateDraft(t, on.value[t.key] ?? t.enabled_by_default, props.flows);
const addAll = useAction(() => flowActions.createAll(templates.value.map(draft)), {
  invalidate: [keys.workflows],
  success: (r) => $t("已添加 {n} 个流程", { n: r.workflows?.length ?? 0 }),
  onSuccess: (r) => {
    open.value = false;
    emit("added", r.workflows ?? []);
  },
});

function use(i: number) {
  open.value = false;
  emit("use", draft(templates.value[i]!));
}
</script>

<template>
  <AdaptiveSheet v-model:open="open" class="at-dialog w-[calc(100%-2rem)] max-w-[960px]" width="960px" detent="large" :aria-label="$t('从模板新建')">
    <template #header>
      <div class="flex flex-col gap-1.5 pr-6">
        <h2 class="text-lg font-semibold">{{ $t("从模板新建") }}</h2>
        <p class="text-[13px] leading-5 text-muted-foreground">{{ $t("选一个模板进入编辑器，保存前都可以改；也可以一次把全部模板添加进来。") }}</p>
      </div>
    </template>
    <Loading v-if="list.isLoading.value" />
    <p v-else-if="list.isError.value" class="text-[13px] text-destructive">{{ $t("模板加载失败：{error}", { error: errorText(list.error.value) }) }}</p>
    <div v-else class="grid gap-3 md:grid-cols-2">
      <div v-for="(c, i) in cards" :key="c.key" :data-template="c.key" class="flex min-w-0 flex-col gap-2 rounded-xl border p-3 transition-colors hover:border-brand/60">
        <FlowCard :flow="c.view" :roles="[]" :notes="false" :delivery="c.delivery" />
        <div class="mt-auto flex items-center justify-between gap-2">
          <label class="flex items-center gap-1.5 text-[13px]">
            <el-switch v-model="on[c.key]" :aria-label="$t('{name} 默认启用', { name: c.view.name })" />
            {{ $t("默认启用") }}
          </label>
          <el-button type="primary" plain size="small" @click="use(i)">{{ $t("用这个模板") }}</el-button>
        </div>
      </div>
    </div>
    <template #footer>
      <div class="flex w-full flex-wrap items-start justify-between gap-3 pt-1 text-left">
        <el-button @click="open = false; emit('blank')">{{ $t("从空白开始") }}</el-button>
        <div class="flex min-w-0 flex-1 basis-72 flex-col items-end gap-1">
          <el-button type="primary" :loading="addAll.isPending.value" :disabled="!templates.length" @click="addAll.mutate()">{{ $t("一次添加全部") }}</el-button>
          <span class="text-right text-xs leading-5 text-muted-foreground">按每张卡片的“默认启用”开关添加：开着的会自动用到所有项目，关着的要到 项目设置 → 流程和交付 里手动启用。</span>
        </div>
      </div>
    </template>
  </AdaptiveSheet>
</template>
