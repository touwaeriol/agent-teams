<script setup lang="ts">
// 会话管理: the role's context limit and when its sessions compact or start fresh (shared-members.md §5.1).
// The percentages are of the role's own limit, not of the model's window.
import { $t } from "@/i18n";
import { computed, watch } from "vue";
import type { RoleView } from "@/api/views";
import Field from "@/components/common/Field.vue";
import { contextDefaults, contextProblems, contextTokens, hasContextDefaults, inTaskThreshold, thresholdText } from "@/lib/roles";
import NumberInput from "./NumberInput.vue";

const d = defineModel<RoleView>({ required: true });
const member = computed(() => d.value.tier === "member");
const between = computed(() => {
  const t = contextTokens(d.value.context_limit, d.value.compact_between_pct);
  return t ? $t("，即 {t}", { t }) : "";
});
const inTask = computed(() => thresholdText(inTaskThreshold(d.value)));
const problems = computed(() => contextProblems(d.value));
const reset = () => Object.assign(d.value, contextDefaults(d.value));
// Another kind of role (e.g. dev → read-only) takes that kind's defaults unless the settings were edited.
watch(
  () => [d.value, d.value.tier, d.value.read_only] as const,
  ([role, tier, readOnly], [oldRole, oldTier, oldReadOnly]) => {
    if (role === oldRole && hasContextDefaults(role, { tier: oldTier, read_only: oldReadOnly })) Object.assign(role, contextDefaults({ tier, read_only: readOnly }));
  },
);
</script>

<template>
  <section class="flex flex-col gap-3 rounded-lg border px-3 py-3" :aria-label="$t('会话管理')">
    <div class="flex items-center justify-between gap-3">
      <span class="text-[13px] font-medium">{{ $t("会话管理（上下文和压缩）") }}</span>
      <el-button size="small" text @click="reset">{{ $t("按岗位类型恢复默认") }}</el-button>
    </div>
    <div class="grid gap-3 sm:grid-cols-2">
      <Field v-slot="{ id }" :label="$t('上下文上限（token）')" :hint="$t('例如 600000，至少 100000。下面的比例都相对它，不是模型本身的窗口：1M 窗口的模型设 600K，60% 就是 360K；超过模型窗口时按窗口算。留空 = 模型窗口')">
        <NumberInput :id="id" v-model="d.context_limit" :placeholder="$t('模型窗口')" />
      </Field>
      <Field v-slot="{ id }" :label="$t('任务中自动压缩（%）')" :hint="$t('做任务时用到上限的这个比例{inTask}，运行时自己压缩。留空 = 运行时默认', { inTask })">
        <NumberInput :id="id" v-model="d.compact_in_task_pct" :placeholder="$t('运行时默认')" />
      </Field>
      <Field v-if="member" v-slot="{ id }" :label="$t('领任务时压缩（%）')" :hint="$t('领下一个任务时已用 ≥ 上限的这个比例{between}，先压缩再发任务。留空 = 不压缩', { between })">
        <NumberInput :id="id" v-model="d.compact_between_pct" :placeholder="$t('不压缩')" />
      </Field>
      <Field v-if="member" v-slot="{ id }" :label="$t('连续几个任务后换新会话')" :hint="$t('同一讨论串里一个会话做满这么多任务就关掉、开新会话（审查岗建议 1）。0 = 不按次数')">
        <NumberInput :id="id" v-model="d.clear_after_tasks" placeholder="0" />
      </Field>
    </div>
    <Field v-slot="{ id }" :label="$t('压缩时要保留什么')" :hint="$t('拼进压缩指令，例如任务 id、分支、改过的文件、没做完的事')">
      <el-input :id="id" v-model="d.compact_focus" type="textarea" :rows="2" />
    </Field>
    <ul v-if="problems.length" class="text-[12px] text-destructive" role="alert">
      <li v-for="p in problems" :key="p">{{ p }}</li>
    </ul>
  </section>
</template>
