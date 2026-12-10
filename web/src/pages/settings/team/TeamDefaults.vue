<script setup lang="ts">
// 团队默认 above the role list (#157): the compaction threshold a role with none inherits; empty = each runtime's own
// default (Antigravity compacts on its own; its threshold cannot be set). Saved with the roles.
import Card from "@/components/app/Card.vue";
import { $t } from "@/i18n";
import type { RoleDefaults } from "@/api/views";
import StatusBadge from "@/components/common/StatusBadge.vue";
import { builtinCompactNote, compactProblem } from "@/lib/compact";
import { RUNTIME_SPECS } from "@/lib/runtimes";
import TokenInput from "./TokenInput.vue";

defineProps<{ narrow?: boolean }>();
const d = defineModel<RoleDefaults>({ required: true });
const set = (v: number | null | undefined) => (d.value = { ...d.value, compact_at_tokens: v ?? null });
</script>

<template>
  <Card class="flex-row flex-wrap items-center gap-x-4 gap-y-2 rounded-xl px-4 py-3" :aria-label="$t('团队默认')" data-team-defaults>
    <span class="flex flex-col">
      <span class="text-[11px] font-medium text-muted-foreground">{{ $t("团队默认") }}</span>
      <span class="text-[13px] font-semibold">{{ $t("上下文自动压缩阈值") }}</span>
    </span>
    <TokenInput :model-value="d.compact_at_tokens" class="!w-[180px]" :placeholder="$t('空 = runtime 默认')" :tone="compactProblem(d.compact_at_tokens) ? 'bad' : undefined" :aria-label="$t('团队默认压缩阈值')" @update:model-value="set" />
    <span class="flex min-w-0 flex-1 flex-wrap items-center gap-1.5 text-xs text-muted-foreground">
      <template v-if="narrow">{{ $t("岗位留空即继承") }}</template>
      <template v-else>
        {{ $t("岗位留空即继承；这里也留空时按各 runtime 自己的默认：") }}
        <StatusBadge v-for="r in RUNTIME_SPECS" :key="r.id" :tone="r.compacts ? 'ok' : 'neutral'" :label="`${r.label} ${r.compacts ? $t('自动') : $t('自带')}`" :title="r.compacts ? undefined : builtinCompactNote()" class="px-2 py-px text-[11px] font-normal" />
      </template>
    </span>
    <p v-if="compactProblem(d.compact_at_tokens)" class="basis-full text-xs text-destructive" role="alert">{{ compactProblem(d.compact_at_tokens) }}</p>
  </Card>
</template>
