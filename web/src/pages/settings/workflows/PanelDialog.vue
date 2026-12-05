<script setup lang="ts">
// 插入多人会审: how many copies and on which agents, cross reviews (each copy reviewed on another
// agent) or everyone reviews every copy, and the reviewers' agents. 插入 spreads it into plain steps.
import AdaptiveSheet from "@/components/common/AdaptiveSheet.vue";
import { $t } from "@/i18n";
import { computed, ref, watch } from "vue";
import Field from "@/components/common/Field.vue";
import type { RoleChoice } from "./flow";
import { MAX_COPIES, MIN_COPIES, crossAgents, panelDefaults, type AgentChoice, type PanelOptions } from "./panel";

const props = defineProps<{ agents: AgentChoice[]; roles: RoleChoice[]; after?: string }>();
const open = defineModel<boolean>("open", { required: true });
const emit = defineEmits<{ insert: [o: PanelOptions] }>();
const o = ref<PanelOptions>(panelDefaults());
watch(open, (v) => v && (o.value = panelDefaults()));

const reviewers = computed(() => (o.value.mode === "cross" ? o.value.count : o.value.reviewers));
const members = computed(() => props.roles.filter((r) => r.value !== "lead"));

function setCount(n: number) {
  const agents = Array.from({ length: n }, (_, i) => o.value.agents[i] ?? "");
  o.value = { ...o.value, count: n, agents, reviewAgents: o.value.mode === "cross" ? crossAgents(agents) : o.value.reviewAgents };
}
function setAgent(i: number, v: string) {
  const agents = o.value.agents.map((a, k) => (k === i ? v : a));
  o.value = { ...o.value, agents, reviewAgents: o.value.mode === "cross" ? crossAgents(agents) : o.value.reviewAgents };
}
function setMode(mode: PanelOptions["mode"]) {
  o.value = { ...o.value, mode, reviewAgents: mode === "cross" ? crossAgents(o.value.agents) : o.value.reviewAgents.slice(0, o.value.reviewers) };
}
const setReviewAgent = (i: number, v: string) => (o.value = { ...o.value, reviewAgents: Array.from({ length: reviewers.value }, (_, k) => (k === i ? v : (o.value.reviewAgents[k] ?? ""))) });

function insert() {
  emit("insert", o.value);
  open.value = false;
}
</script>

<template>
  <AdaptiveSheet v-model:open="open" :align-center="false" plain-title :title="$t('插入多人会审')" class="" width="min(480px, calc(100vw - 2rem))">
    <div class="flex flex-col gap-4">
      <p class="text-xs leading-5 text-muted-foreground">{{ after ? $t("接在“{step}”后面：几个人各自独立做，再审核，最后由一个合并步骤合成一份。", { step: after }) : $t("几个人各自独立做，再审核，最后由一个合并步骤合成一份。插入后可以再改。") }}</p>
      <div class="grid grid-cols-2 gap-3">
        <Field v-slot="{ id }" :label="$t('份数')">
          <el-input-number :id="id" :model-value="o.count" :min="MIN_COPIES" :max="MAX_COPIES" size="small" @update:model-value="(v: number | undefined) => setCount(v ?? MIN_COPIES)" />
        </Field>
        <Field v-slot="{ id }" :label="$t('谁来做')">
          <el-select :id="id" v-model="o.role" size="small" :placeholder="$t('不指定')">
            <el-option value="" :label="$t('不指定')" />
            <el-option v-for="r in members" :key="r.value" :value="r.value" :label="r.label" />
          </el-select>
        </Field>
      </div>
      <div class="flex flex-col gap-1.5">
        <span class="text-[13px] font-medium text-foreground/85">{{ $t("各份的 agent") }}</span>
        <div v-for="i in o.count" :key="i" class="flex items-center gap-2 text-xs">
          <span class="w-12 shrink-0 text-muted-foreground">{{ $t("第 {n} 份", { n: i }) }}</span>
          <el-select :placeholder="$t('不限')" size="small" :model-value="o.agents[i - 1] ?? ''" :aria-label="$t('第 {n} 份', { n: i })" @update:model-value="(v: string) => setAgent(i - 1, v)">
            <el-option v-for="a in agents" :key="a.value" :value="a.value" :label="a.label" />
          </el-select>
        </div>
      </div>
      <Field :label="$t('审核方式')">
        <el-radio-group :model-value="o.mode" size="small" @update:model-value="(v) => setMode(v as PanelOptions['mode'])">
          <el-radio-button value="cross">{{ $t("交叉审核") }}</el-radio-button>
          <el-radio-button value="all">{{ $t("全员审全部") }}</el-radio-button>
        </el-radio-group>
        <template #hint>{{ o.mode === "cross" ? $t("每份由另一个 agent 审一次。") : $t("每个审核者各自审全部候选。") }}</template>
      </Field>
      <div class="grid grid-cols-2 gap-3">
        <Field v-if="o.mode === 'all'" v-slot="{ id }" :label="$t('审核人数')">
          <el-input-number :id="id" v-model="o.reviewers" :min="MIN_COPIES" :max="MAX_COPIES" size="small" />
        </Field>
        <Field v-slot="{ id }" :label="$t('谁来审')">
          <el-select :id="id" v-model="o.reviewRole" size="small" :placeholder="$t('不指定')">
            <el-option value="" :label="$t('不指定')" />
            <el-option v-for="r in members" :key="r.value" :value="r.value" :label="r.label" />
          </el-select>
        </Field>
      </div>
      <div class="flex flex-col gap-1.5">
        <span class="text-[13px] font-medium text-foreground/85">{{ $t("审核者的 agent") }}</span>
        <div v-for="i in reviewers" :key="i" class="flex items-center gap-2 text-xs">
          <span class="w-12 shrink-0 text-muted-foreground">{{ $t("审核 {x}", { x: String.fromCharCode(64 + i) }) }}</span>
          <el-select :placeholder="$t('不限')" size="small" :model-value="o.reviewAgents[i - 1] ?? ''" :aria-label="$t('审核 {x}', { x: String.fromCharCode(64 + i) })" @update:model-value="(v: string) => setReviewAgent(i - 1, v)">
            <el-option v-for="a in agents" :key="a.value" :value="a.value" :label="a.label" />
          </el-select>
        </div>
      </div>
    </div>
    <template #footer>
      <el-button @click="open = false">{{ $t("取消") }}</el-button>
      <el-button type="primary" @click="insert">{{ $t("插入") }}</el-button>
    </template>
  </AdaptiveSheet>
</template>
