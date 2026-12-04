<script setup lang="ts">
// One role template: name and tier, count, menu (编辑详情 / 删除岗位), the agent configurations
// (AgentPlanList: runtime, model typed by hand, candidate nodes, on/off), the rule line,
// look, skills, MCP servers and remote servers, and (members) permission mode. Emits patches; the page keeps the draft.
import Card from "@/components/app/Card.vue";
import { $t } from "@/i18n";
import { MoreHorizontal } from "lucide-vue-next";
import { computed, ref } from "vue";
import { useMcpServers, useRuntimeCaps, useServers, useSkills } from "@/api/queries";
import type { RoleView } from "@/api/views";
import DropdownMenu from "@/components/common/DropdownMenu.vue";
import type { OfficeLayout } from "@/office";
import { noNativeSkills } from "@/lib/builtinTools";
import { canHaveServers, canHaveSkills, countText, isReadOnly, LEVEL, readOnlyCaveat, roleName, ruleText } from "@/lib/roles";
import { endpoint } from "@/lib/servers";
import type { RoleAgent } from "@/lib/agents";
import AgentPlanList from "./AgentPlanList.vue";
import CommandEditor from "./CommandEditor.vue";
import LookEditor from "./LookEditor.vue";
import PermissionField from "./PermissionField.vue";
import RoleDialog from "./RoleDialog.vue";
import CapsPicker, { type Choice } from "./CapsPicker.vue";

/** agentErrors: the server's problems with the role's agents by row (-1: the list itself, agentFieldErrors). */
const props = defineProps<{ role: RoleView; layout: OfficeLayout; roles?: RoleView[]; agentErrors?: Map<number, string[]> }>();
const emit = defineEmits<{ change: [patch: Partial<RoleView>]; remove: [] }>();
const level = computed(() => LEVEL[props.role.tier]);
const editing = ref(false);
const COMMANDS: Record<string, () => void> = { edit: () => (editing.value = true), remove: () => emit("remove") };
const member = computed(() => props.role.tier === "member");
const skills = useSkills();
const caps = useRuntimeCaps();
const skillGaps = computed(() => noNativeSkills(props.role, caps.value).join(" / "));
const mcp = useMcpServers();
const servers = useServers();
const serverChoices = computed<Choice[]>(() => (servers.data.value ?? []).map((s) => ({ name: s.name, description: endpoint(s), icon: "" })));
const showServers = computed(() => canHaveServers(props.role) || (props.role.servers ?? []).length > 0);
const skillChoices = computed<Choice[]>(() => (skills.data.value?.skills ?? []).map((s) => ({ name: s.name, description: s.description, icon: s.icon, builtin: s.builtin })));
const mcpChoices = computed<Choice[]>(() =>
  (mcp.data.value?.servers ?? []).map((m) => ({ name: m.name, description: m.description, icon: m.icon, note: m.read_only ? $t("只读") : $t("可写") })),
);
const setAgents = (agents: RoleAgent[]) => emit("change", { agents });
function save(r: RoleView) {
  emit("change", r);
  editing.value = false;
}
</script>

<template>
  <Card as="article" class="gap-3.5 p-[18px]">
    <div class="flex items-start justify-between gap-2.5">
      <div class="flex flex-col gap-1">
        <span class="flex items-center gap-2">
          <span class="text-base font-semibold">{{ roleName(role) }}</span>
          <span class="rounded-full px-2 py-0.5 text-[11px]" :style="{ background: level.bg, color: level.fg }">{{ level.label }}</span>
        </span>
        <span class="text-[13px] leading-[21px] text-[#4A4843]">{{ role.description || $t("还没有职责说明。") }}</span>
      </div>
      <span class="flex items-center gap-1">
        <span class="whitespace-nowrap text-xs text-muted-foreground">{{ countText(role) }}</span>
        <DropdownMenu placement="bottom-end" @command="(c: string) => COMMANDS[c]?.()">
          <button type="button" :aria-label="$t('{role} 的菜单', { role: roleName(role) })" class="flex size-7 items-center justify-center rounded-md text-muted-foreground hover:bg-raised">
            <MoreHorizontal class="size-4" />
          </button>
          <template #menu>
            <el-dropdown-item command="edit">{{ $t("编辑详情") }}</el-dropdown-item>
            <el-dropdown-item v-if="member" command="remove" class="is-destructive">{{ $t("删除岗位") }}</el-dropdown-item>
          </template>
        </DropdownMenu>
      </span>
    </div>
    <AgentPlanList :role="role" :roles="roles" :errors="agentErrors" @change="setAgents" />
    <span class="rounded-lg bg-background px-2.5 py-2 text-xs leading-[19px] text-[#4A4843]">{{ ruleText(role) }}</span>
    <span v-if="readOnlyCaveat(role)" class="rounded-lg bg-[hsl(var(--warn)/0.12)] px-2.5 py-2 text-xs leading-[19px] text-[hsl(var(--warn))]" data-readonly-caveat>{{ readOnlyCaveat(role) }}</span>
    <LookEditor :role="role" :layout="layout" @change="(look) => emit('change', { look })" />
    <template v-if="canHaveSkills(role)">
      <CapsPicker :label="$t('技能')" :choices="skillChoices" :empty="$t('技能库是空的')" :model-value="role.skills ?? []" @update:model-value="(skills: string[]) => emit('change', { skills })" />
      <span v-if="skillGaps && (role.skills ?? []).length" class="text-xs text-warn" data-skill-gap>{{ $t("{list} 不支持原生加载技能", { list: skillGaps }) }}</span>
      <CapsPicker
        :label="$t('MCP')"
        :choices="mcpChoices"
        :empty="$t('还没有 MCP 服务器')"
        :model-value="role.mcp_servers ?? []"
        @update:model-value="(mcp_servers: string[]) => emit('change', { mcp_servers })"
      />
      <span v-if="isReadOnly(role) && (role.mcp_servers ?? []).length" class="text-xs text-muted-foreground">{{ $t("只读岗位只会拿到标了只读的 MCP 服务器。") }}</span>
    </template>
    <template v-if="showServers">
      <CapsPicker
        :label="$t('服务器')"
        :choices="serverChoices"
        :empty="$t('还没有服务器')"
        :model-value="role.servers ?? []"
        @update:model-value="(servers: string[]) => emit('change', { servers })"
      />
      <span v-if="!canHaveServers(role)" class="text-xs text-warn">{{ $t("只有非只读的成员岗位能访问服务器，请取消勾选。") }}</span>
    </template>
    <PermissionField v-if="member && !isReadOnly(role)" :role="role" @change="(p) => emit('change', p)" />
    <CommandEditor :role="role" @change="(p) => emit('change', p)" />
    <RoleDialog v-model:open="editing" :role="role" @save="save" />
  </Card>
</template>
