<script setup lang="ts">
// 上下文自动压缩阈值 of a role (#157): empty inherits the team default (then each runtime's own); a value at least
// 100k. Per agent: its model's observed window and whether the runtime takes the threshold (Antigravity compacts on its own,
// around 512K, and cannot be configured).
// A threshold above a model's window is only a warning, never a block.
import { $t } from "@/i18n";
import { computed } from "vue";
import type { RoleDefaults, RoleView } from "@/api/views";
import StatusBadge from "@/components/common/StatusBadge.vue";
import type { Tone } from "@/components/common/tone";
import { agentCompact, agentModel, builtinCompactNote, compactProblem, effectiveThreshold, overWindow, tokenText, type AgentCompact } from "@/lib/compact";
import { runtimeLabel } from "@/lib/runtimes";
import TokenInput from "./TokenInput.vue";

const props = defineProps<{ role: RoleView; defaults: RoleDefaults; windows?: Record<string, number> | null }>();
const emit = defineEmits<{ change: [patch: Partial<RoleView>] }>();
const own = computed(() => props.role.compact_at_tokens ?? null);
const effective = computed(() => effectiveThreshold(props.role, props.defaults));
const team = computed(() => tokenText(props.defaults.compact_at_tokens) || $t("各 runtime 默认"));
const problem = computed(() => compactProblem(own.value));
const rows = computed(() => agentCompact(props.role, problem.value ? null : effective.value.tokens, props.windows));
const over = computed(() => overWindow(rows.value));
const BADGE: Record<AgentCompact["state"], (x: AgentCompact) => { tone: Tone; label: string; title?: string }> = {
  ok: () => ({ tone: "ok", label: $t("支持") }),
  over: (x) => ({ tone: "warn", label: $t("超出 · 按 {w} 算", { w: tokenText(x.window) }) }),
  builtin: () => ({ tone: "neutral", label: $t("自带 · 不可配"), title: builtinCompactNote() }),
};
const set = (v: number | null | undefined) => emit("change", { compact_at_tokens: v ?? null });
</script>

<template>
  <div class="flex flex-col gap-2.5" data-compact-field>
    <div class="flex flex-wrap items-center gap-x-3 gap-y-1.5">
      <TokenInput
        :model-value="role.compact_at_tokens"
        class="!w-[200px]"
        :placeholder="$t('继承 {v}', { v: team })"
        :tone="problem ? 'bad' : over ? 'warn' : undefined"
        :aria-label="$t('上下文自动压缩阈值')"
        @update:model-value="set"
      />
      <span v-if="own == null" class="text-[13px] text-muted-foreground" data-compact-inherit>{{ $t("继承：{v}（团队默认）", { v: team }) }}</span>
      <span v-else class="flex items-center gap-1 text-[13px] text-muted-foreground">
        {{ $t("团队默认 {v}", { v: team }) }} ·
        <el-button text size="small" class="!ml-0 !px-1" data-compact-reset @click="set(null)">{{ $t("恢复继承") }}</el-button>
      </span>
    </div>
    <p class="text-xs leading-[19px] text-muted-foreground">{{ $t("可写 256k、1.2M 或 600000，至少 100k。用到这么多输入 tokens 时运行时自动压缩；留空 = 继承团队默认。") }}</p>
    <p v-if="problem" class="text-xs text-destructive" role="alert" data-compact-problem>{{ problem }}</p>
    <p v-else-if="over" class="rounded-lg bg-[hsl(var(--warn)/0.12)] px-2.5 py-2 text-xs leading-[19px] text-[hsl(var(--warn))]" data-compact-over>
      {{ $t("{t} 超过了方案 {n} 模型 {model} 的上下文长度 {w}，不会在到达阈值前压缩：运行时会按模型上限自动处理。", { t: tokenText(effective.tokens), n: over.index + 1, model: over.model, w: tokenText(over.window) }) }}
    </p>
    <div class="overflow-hidden rounded-lg border text-[13px]">
      <div class="grid grid-cols-[minmax(0,1fr)_6rem_auto] gap-3 bg-raised/50 px-3 py-1.5 text-xs text-muted-foreground">
        <span>{{ $t("方案") }}</span><span>{{ $t("模型上下文") }}</span><span>{{ $t("压缩阈值") }}</span>
      </div>
      <div v-for="(x, i) in rows" :key="x.agent.id || i" :class="['grid grid-cols-[minmax(0,1fr)_6rem_auto] items-center gap-3 border-t px-3 py-1.5', !x.agent.enabled && 'opacity-60']" data-compact-row>
        <span class="truncate">{{ i + 1 }} · {{ runtimeLabel(x.agent.runtime) }} <span class="at-mono text-muted-foreground">{{ agentModel(x.agent) }}</span></span>
        <span class="at-mono text-muted-foreground">{{ x.window ? tokenText(x.window) : "—" }}</span>
        <StatusBadge v-bind="BADGE[x.state](x)" class="justify-self-start px-2 py-px text-[11px] font-normal" :data-compact-state="x.state" />
      </div>
    </div>
  </div>
</template>
