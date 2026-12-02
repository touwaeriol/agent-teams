<script setup lang="ts">
// The step panel's 用哪个 agent, 模型 and 多人独立 (work and review steps: several members do it
// independently, each copy on the agent picked for it or any).
import { $t } from "@/i18n";
import { computed } from "vue";
import type { FlowStep } from "@/api/views";
import Field from "@/components/common/Field.vue";
import { MODEL_ID } from "@/lib/models";
import { MAX_COPIES, MIN_COPIES, type AgentChoice } from "./panel";

const props = defineProps<{ step: FlowStep; agents: AgentChoice[] }>();
const emit = defineEmits<{ patch: [p: Partial<FlowStep>] }>();
const multiOk = computed(() => props.step.kind === "work" || props.step.kind === "review" || !props.step.kind);
const badModel = computed(() => !!props.step.model && !MODEL_ID.test(props.step.model));
const count = computed(() => props.step.multi?.count ?? MIN_COPIES);

const opt = (v: string) => v || undefined;
const setMulti = (on: boolean) => emit("patch", { multi: on ? { count: MIN_COPIES, agents: [] } : undefined });
const setCount = (n: number) => emit("patch", { multi: { count: n, agents: (props.step.multi?.agents ?? []).slice(0, n) } });
function setCopyAgent(i: number, v: string) {
  const agents = Array.from({ length: count.value }, (_, k) => (k === i ? v : (props.step.multi?.agents?.[k] ?? "")));
  while (agents.length && !agents[agents.length - 1]) agents.pop();
  emit("patch", { multi: { count: count.value, agents } });
}
</script>

<template>
  <Field v-slot="{ id }" :label="$t('用哪个 agent')" :hint="$t('不限时按岗位的方案顺序；选了是建议，组长派任务时带上。')">
    <el-select :placeholder="$t('不限')" :id="id" :model-value="step.agent ?? ''" @update:model-value="(v: string) => emit('patch', { agent: opt(v) })">
      <el-option v-for="a in agents" :key="a.value" :value="a.value" :label="a.label" />
    </el-select>
  </Field>
  <Field v-slot="{ id }" :label="$t('模型（可选）')">
    <el-input :id="id" :model-value="step.model ?? ''" maxlength="100" :placeholder="$t('比如：gpt-5.5')" @update:model-value="(v: string) => emit('patch', { model: opt(v.trim()) })" />
    <p v-if="badModel" class="text-xs text-destructive">{{ $t("模型 ID 格式不对") }}</p>
  </Field>
  <div v-if="multiOk" class="flex flex-col gap-2">
    <div class="flex flex-col">
      <el-checkbox :model-value="!!step.multi" @update:model-value="(v: boolean | string | number) => setMulti(!!v)">{{ $t("多人独立") }}</el-checkbox>
      <span class="text-xs leading-5 text-muted-foreground">{{ $t("几个人各自独立做同一件事，互相看不到；之后由审核和会议合并。") }}</span>
    </div>
    <template v-if="step.multi">
      <Field v-slot="{ id }" :label="$t('份数')">
        <el-input-number :id="id" :model-value="count" :min="MIN_COPIES" :max="MAX_COPIES" size="small" @update:model-value="(v: number | undefined) => setCount(v ?? MIN_COPIES)" />
      </Field>
      <div v-for="i in count" :key="i" class="flex items-center gap-2 text-xs">
        <span class="w-12 shrink-0 text-muted-foreground">{{ $t("第 {n} 份", { n: i }) }}</span>
        <el-select :placeholder="$t('不限')" size="small" :model-value="step.multi.agents?.[i - 1] ?? ''" :aria-label="$t('第 {n} 份', { n: i })" @update:model-value="(v: string) => setCopyAgent(i - 1, v)">
          <el-option v-for="a in agents" :key="a.value" :value="a.value" :label="a.label" />
        </el-select>
      </div>
    </template>
  </div>
</template>
