<script setup lang="ts">
/**
 * An agent pick (#151): one agent of the tier's role (only those some node can run now, plus the
 * picked one), a model of its runtime ('' = the agent's) and, with `effort`, a thinking effort.
 * `auto` labels the '' option (the lead: 自动 / 项目默认); without it an agent is required. Emits
 * the whole pick at once, so a page that saves on change sends one request per change. Used by
 * 项目设置, 新建项目 and 转发 (组长方案).
 */
import { computed } from "vue";
import { useNodes, useRoles } from "@/api/queries";
import { $t } from "@/i18n";
import { fromEffortChoice, pickOptions, tierAgents, toEffortChoice, withAgent, type AgentPick, type PickTier } from "@/lib/agentPick";
import type { Runtime } from "@/lib/models";
import { effortChoices } from "@/lib/projectSettings";
import ModelPicker from "./ModelPicker.vue";

const props = defineProps<{ tier: PickTier; label: string; auto?: string; effort?: boolean; live?: boolean; size?: "default" | "small" }>();
const pick = defineModel<AgentPick>({ required: true });
const roles = useRoles();
const nodes = useNodes();
const options = computed(() => pickOptions(tierAgents(roles.data.value?.roles ?? undefined, props.tier), Array.isArray(nodes.data.value) ? nodes.data.value : null, pick.value.agent));
const picked = computed(() => options.value.find((o) => o.id === pick.value.agent));
const efforts = computed(() => effortChoices(picked.value?.runtime));
const runtimeOf = (id: string) => options.value.find((o) => o.id === id)?.runtime;
const set = (patch: Partial<AgentPick>) => (pick.value = { ...pick.value, ...patch });
</script>

<template>
  <div class="flex flex-wrap items-start gap-2" data-testid="agent-picker">
    <!-- With `auto`, '' is the 自动 option, not "nothing picked" (Element Plus shows the placeholder for ''). -->
    <el-select :model-value="pick.agent" :empty-values="auto ? [null, undefined] : undefined" :aria-label="label" :size="size" :placeholder="$t('选择方案')" class="at-select-36 !w-[min(200px,48vw)]" @update:model-value="(v: string) => (pick = withAgent(pick, v, runtimeOf(v)))">
      <el-option v-if="auto" value="" :label="auto" />
      <el-option v-for="o in options" :key="o.id" :value="o.id" :label="o.label" />
    </el-select>
    <ModelPicker
      v-if="picked"
      :model-value="pick.model"
      :live="live"
      :runtime="picked.runtime as Runtime"
      :label="$t('{label}的模型', { label })"
      :placeholder="picked.placeholder"
      :size="size"
      class="at-select-36 !w-[min(180px,40vw)]"
      @update:model-value="(model: string) => set({ model })"
    />
    <el-select
      v-if="effort && efforts.length"
      :model-value="toEffortChoice(pick.effort)"
      :aria-label="$t('{label}的思考强度', { label })"
      :size="size"
      class="at-select-36 !w-[112px]"
      @update:model-value="(v: string) => set({ effort: fromEffortChoice(v) })"
    >
      <el-option v-for="e in efforts" :key="toEffortChoice(e.value)" :value="toEffortChoice(e.value)" :label="e.value ? e.label : $t('强度跟随岗位')" />
    </el-select>
  </div>
</template>
