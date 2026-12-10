<script setup lang="ts">
// 内置工具 (#96): all (default) / allow / deny, then the names to allow or deny grouped by the
// role's enabled runtimes, each with its support badge. Names and support come from the server's
// capability table; a runtime that cannot narrow its tools says so instead of listing any.
import { $t } from "@/i18n";
import { computed, ref, watch } from "vue";
import { useRuntimeCaps } from "@/api/queries";
import type { RoleView } from "@/api/views";
import StatusBadge from "@/components/common/StatusBadge.vue";
import { BUILTIN_MODES, builtinTools, fixedToolLimits, hiddenTools, MODE_HINT, SUPPORT, switchMode, toggleTool, toolGroups, type BuiltinMode, type ToolGroup } from "@/lib/builtinTools";
import ToggleChip from "./ToggleChip.vue";

const d = defineModel<RoleView>({ required: true });
const caps = useRuntimeCaps();
const value = computed(() => builtinTools(d.value));
const groups = computed(() => toolGroups(d.value, caps.value));
const hidden = computed(() => hiddenTools(d.value, caps.value));
// The mode the list was ticked under (all until allow / deny is picked): see switchMode.
const listMode = ref<BuiltinMode>(value.value.mode);
watch(() => d.value.id || d.value.role, () => (listMode.value = value.value.mode)); // another role opened
const setMode = (mode: BuiltinMode) => {
  d.value = { ...d.value, builtin_tools: switchMode(value.value, mode, listMode.value) };
  if (mode !== "all") listMode.value = mode;
};
const setTools = (tools: string[]) => (d.value = { ...d.value, builtin_tools: { ...value.value, tools } });
const toggle = (name: string, on: boolean) => setTools(toggleTool(value.value.tools, name, on));
const clearHidden = () => setTools(value.value.tools.filter((t) => !hidden.value.includes(t)));
// allow with names of other runtimes only: this runtime keeps all of its tools (the node's rule).
const fallsBackToAll = (g: ToolGroup) => g.info.builtin_tools !== "none" && value.value.mode === "allow" && value.value.tools.length > 0 && g.checked === 0;
</script>

<template>
  <section class="flex flex-col gap-2.5" :aria-label="$t('内置工具')" data-builtin-tools>
    <div class="flex flex-wrap items-center justify-between gap-2">
      <span class="text-[13px] font-medium">{{ $t("内置工具") }}</span>
      <el-radio-group :model-value="value.mode" size="small" @update:model-value="(m) => setMode(m as BuiltinMode)">
        <el-radio-button v-for="m in BUILTIN_MODES" :key="m.id" :value="m.id" :data-mode="m.id">{{ m.label }}</el-radio-button>
      </el-radio-group>
    </div>
    <span class="text-xs leading-[18px] text-muted-foreground" data-mode-hint>{{ MODE_HINT[value.mode] }}</span>
    <span v-if="fixedToolLimits(d)" class="rounded-lg bg-[hsl(var(--warn)/0.12)] px-2.5 py-2 text-xs leading-[19px] text-[hsl(var(--warn))]" data-fixed-limits>
      {{ $t("只读或只用平台工具的限制优先，勾选写工具无效。") }}
    </span>
    <template v-if="value.mode !== 'all'">
      <div v-for="g in groups" :key="g.info.id" class="flex flex-col gap-1.5" :data-tool-group="g.info.id">
        <span class="flex items-center gap-2 text-xs">
          <span class="font-medium">{{ g.info.title }}</span>
          <StatusBadge :tone="SUPPORT[g.info.builtin_tools].tone" :label="SUPPORT[g.info.builtin_tools].label" class="px-2 py-px text-[11px]" />
          <span class="text-muted-foreground">{{ SUPPORT[g.info.builtin_tools].note }}</span>
        </span>
        <span v-if="g.info.tool_names?.length" class="flex flex-wrap gap-1.5">
          <ToggleChip v-for="n in g.info.tool_names" :key="n" :on="value.tools.includes(n)" class="at-mono" @click="toggle(n, !value.tools.includes(n))">{{ n }}</ToggleChip>
        </span>
        <span v-if="fallsBackToAll(g)" class="text-[11px] leading-4 text-muted-foreground" data-falls-back>{{ $t("这个 runtime 一个都没勾，按全部开启") }}</span>
      </div>
      <span v-if="hidden.length" class="flex items-center justify-between gap-2 text-[11px] leading-4 text-muted-foreground" data-hidden-tools :title="hidden.join(', ')">
        {{ $t("另有 {n} 个不在当前方案中的名字", { n: hidden.length }) }}
        <el-button text size="small" @click="clearHidden">{{ $t("清除") }}</el-button>
      </span>
    </template>
  </section>
</template>
