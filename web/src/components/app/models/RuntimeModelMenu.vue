<script setup lang="ts">
/**
 * The lead's / coordinator's agent menu (#143, #151): the agents of its role a node can run as tabs
 * (disabled ones too; the current one stays, greyed with the reason when it has no node), the
 * models of the tab's runtime (GET /api/session-options; none when the user has no such role), any
 * model id typed by hand (ModelPicker), the effort, a cross-runtime switch waiting for the turn
 * (switch now / cancel) and, for a lead with its own pick, 回到项目默认. Emits picks; ModelTag sends them.
 */
import { Check, Clock } from "lucide-vue-next";
import { computed, ref, watch } from "vue";
import { useSessionOptions } from "@/api/queries";
import { $t } from "@/i18n";
import { validModel, type Runtime } from "@/lib/models";
import { agentTabs, agentText, choiceOf, currentAgent, handingOff, menuChoices, modelRows, rowHint, stateEfforts, type AgentChoice, type Effort, type ModelState, type When } from "@/lib/modelSwitch";
import { cn } from "@/lib/utils";
import ModelPicker from "./ModelPicker.vue";

const props = defineProps<{ state: ModelState; role: string; title: string; disabled?: boolean; touch?: boolean }>();
const emit = defineEmits<{ pick: [choice: AgentChoice, model: string, when?: When]; effort: [effort: Effort]; reset: [] }>();

const coordinator = computed(() => props.state.scope === "coordinator");
const choices = computed(() => menuChoices(props.state));
const efforts = computed(() => stateEfforts(props.state));
const tabs = computed(() => agentTabs(choices.value));
const pending = computed(() => props.state.switch_pending ?? null);
const tab = ref("");
watch(
  () => pending.value?.agent || currentAgent(props.state).id || choices.value[0]?.id || "",
  (id) => (tab.value = id),
  { immediate: true },
);
const choice = computed(() => choiceOf(props.state, tab.value));
const opts = useSessionOptions(() => (choice.value ? props.role : ""), () => choice.value?.runtime ?? "", () => "");
const rows = computed(() => (choice.value ? modelRows(opts.data.value?.models ?? [], choice.value, choice.value.id === currentAgent(props.state).id ? props.state.model : "") : []));
const typed = ref("");
watch(tab, () => (typed.value = ""));
const isCurrent = (id: string) => choice.value?.id === currentAgent(props.state).id && id === props.state.model;

function pick(model: string) {
  if (!choice.value || props.disabled || isCurrent(model)) return;
  emit("pick", choice.value, model);
}
function now() {
  const c = choiceOf(props.state, pending.value?.agent);
  if (c && pending.value) emit("pick", c, pending.value.model, "now");
}
function cancel() {
  const cur = choiceOf(props.state, currentAgent(props.state).id);
  if (cur) emit("pick", cur, props.state.model);
}
const row = (touch?: boolean) => cn("flex w-full items-start gap-2 rounded-lg px-2.5 text-left", touch ? "py-2.5" : "py-1.5", props.disabled ? "cursor-default opacity-70" : "hover:bg-accent");
</script>

<template>
  <div class="flex flex-col text-[13px]" data-testid="runtime-model-menu">
    <div class="flex items-baseline justify-between gap-2 px-2.5 pb-1.5 pt-0.5">
      <span class="text-xs font-semibold text-foreground">{{ title }}</span>
      <span class="text-[11px] text-muted-foreground">{{ coordinator ? $t("保存到项目设置") : $t("本讨论串一直有效") }}</span>
    </div>
    <div v-if="pending" class="mx-1.5 mb-1.5 flex flex-wrap items-center gap-x-2 gap-y-1 rounded-lg bg-[#FEF3C7] px-2.5 py-1.5 text-xs text-[#92400E]" data-testid="switch-pending">
      <Clock class="size-3.5 shrink-0" />
      <span v-if="handingOff(state)" class="min-w-0 flex-1">{{ $t("正在交接到 {to}，读取旧会话的记录…", { to: agentText(pending.runtime, pending.model) }) }}</span>
      <template v-else>
        <span class="min-w-0 flex-1">{{ $t("本轮结束后切换到 {to}", { to: agentText(pending.runtime, pending.model) }) }}</span>
        <button type="button" class="font-medium underline-offset-2 hover:underline" :disabled="disabled" @click="now">{{ $t("立即切换") }}</button>
        <button type="button" class="underline-offset-2 hover:underline" :disabled="disabled" @click="cancel">{{ $t("撤销") }}</button>
      </template>
    </div>
    <p v-if="!tabs.length" class="px-2.5 py-1 text-xs text-muted-foreground">{{ $t("岗位里没有有可用节点的方案。") }}</p>
    <div v-else class="flex gap-1 px-1.5 pb-2" role="tablist" :aria-label="$t('方案')">
      <button
        v-for="t in tabs"
        :key="t.id"
        type="button"
        role="tab"
        :aria-selected="tab === t.id"
        :title="t.reason || undefined"
        :data-agent="t.id"
        :class="cn('min-w-0 flex-1 rounded-lg border px-1.5 py-1 text-center text-xs leading-tight', tab === t.id ? 'border-foreground bg-foreground text-background' : t.ready ? 'hover:bg-accent' : 'bg-raised/60 text-muted-foreground')"
        @click="tab = t.id"
      >
        <span class="block truncate">{{ t.label }}</span>
        <small class="block truncate text-[10.5px] opacity-75">{{ t.sub }}</small>
      </button>
    </div>
    <p v-if="choice && !choice.ready" class="px-2.5 pb-1 text-xs text-[#B45309]" data-testid="agent-not-ready">{{ tabs.find((t) => t.id === choice!.id)?.reason }}</p>
    <div v-if="choice && role" class="scroll-thin flex max-h-[min(36vh,280px)] flex-col overflow-y-auto">
      <button
        v-for="m in rows"
        :key="m.id"
        type="button"
        role="menuitemradio"
        :aria-checked="isCurrent(m.id)"
        :disabled="disabled"
        :data-model="m.id"
        :class="row(touch)"
        @click="pick(m.id)"
      >
        <span class="flex min-w-0 flex-1 flex-col leading-5">
          <span class="truncate font-medium">{{ m.name }}<span v-if="m.id === choice.model" class="ml-1 rounded bg-raised px-1 text-[10.5px] font-normal text-muted-foreground">{{ $t("岗位默认") }}</span></span>
          <span class="truncate text-xs text-muted-foreground">{{ m.name !== m.id ? `${m.id} · ` : "" }}{{ rowHint(state, choice, m.id) }}</span>
        </span>
        <Check v-if="isCurrent(m.id)" class="mt-0.5 size-3.5 shrink-0" />
      </button>
      <p v-if="!opts.data.value?.models?.length" class="px-2.5 py-1 text-xs text-muted-foreground">{{ $t("这个 runtime 还没有会话报告过可选的模型，可以直接输入模型 ID。") }}</p>
    </div>
    <form v-if="choice" class="flex items-start gap-1.5 px-2.5 pt-1" @submit.prevent="validModel(typed) && typed && pick(typed)">
      <ModelPicker v-model="typed" live :runtime="choice.runtime as Runtime" :label="$t('其他模型 ID')" :placeholder="$t('其他模型 ID…')" size="small" class="flex-1" />
      <el-button size="small" native-type="submit" :disabled="disabled || !typed || !validModel(typed)">{{ $t("切换") }}</el-button>
    </form>
    <div v-if="efforts.length" class="flex flex-wrap items-center gap-1 px-2.5 pt-2" role="radiogroup" :aria-label="$t('思考强度')" data-testid="effort-row">
      <span class="mr-1 text-xs text-muted-foreground">{{ $t("思考强度") }}</span>
      <button
        v-for="e in efforts"
        :key="e.value"
        type="button"
        role="radio"
        :aria-checked="state.effort === e.value"
        :disabled="disabled"
        :data-effort="e.value"
        :class="cn('rounded-md border px-1.5 py-0.5 text-[11.5px]', state.effort === e.value ? 'border-foreground/40 bg-raised font-medium' : 'border-transparent hover:bg-accent')"
        @click="state.effort === e.value || emit('effort', e.value)"
      >
        {{ e.label }}
      </button>
    </div>
    <div class="mt-1.5 border-t px-2.5 pt-1.5 text-[11.5px] leading-[18px] text-muted-foreground">
      {{ $t("同一个 runtime 内换模型会沿用当前会话；换到别的 runtime 会新开会话，并迁移完整会话记录。切换一直有效，直到再切换。") }}
      <button v-if="!coordinator && state.source === 'thread'" type="button" class="mt-1 block text-xs text-[#2563EB] hover:underline" :disabled="disabled" data-testid="model-reset" @click="emit('reset')">{{ $t("回到项目默认") }}</button>
    </div>
  </div>
</template>
