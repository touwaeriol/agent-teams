<script setup lang="ts">
/**
 * 启动方案 of a new thread's lead or a new project's coordinator (#143): 自动 (the scheduler picks
 * among the role's agents by load) or one agent of the role (disabled ones too), with a model of its
 * runtime ('' = the agent's own; agentOnly: the page has its own model field). Only that employee's first
 * session; it can be switched later.
 */
import { computed, watch } from "vue";
import { useRoles } from "@/api/queries";
import { $t } from "@/i18n";
import { startAgents } from "@/lib/modelSwitch";
import type { Runtime } from "@/lib/models";
import ModelPicker from "./ModelPicker.vue";

const props = defineProps<{ tier: "lead" | "coordinator"; label: string; agentOnly?: boolean; size?: "default" | "small" }>();
const agent = defineModel<string>("agent", { required: true });
const model = defineModel<string>("model", { default: "" });
const roles = useRoles();
const options = computed(() => startAgents(roles.data.value?.roles?.find((r) => r.tier === props.tier)?.agents ?? []));
const picked = computed(() => options.value.find((o) => o.id === agent.value));
// Another agent: its runtime's model ids differ, so the typed model goes.
watch(agent, () => props.agentOnly || (model.value = ""));
</script>

<template>
  <div :class="agentOnly ? '' : 'grid gap-3 sm:grid-cols-2'" data-testid="start-agent">
    <el-select v-model="agent" :aria-label="label" :size="size" class="at-select-36">
      <el-option value="" :label="$t('自动（按负载在岗位方案里选）')" />
      <el-option v-for="o in options" :key="o.id" :value="o.id" :label="o.label" />
    </el-select>
    <ModelPicker
      v-if="picked && !agentOnly"
      v-model="model"
      live
      :runtime="picked.runtime as Runtime"
      :label="$t('模型')"
      :placeholder="picked.placeholder"
      :size="size"
      class="at-select-36"
    />
  </div>
</template>
