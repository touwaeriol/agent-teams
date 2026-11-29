<script setup lang="ts">
// One role template: name and tier, count, menu (编辑详情 / 删除岗位), runtime, model (every tier,
// typed by hand; "" = the project setting, then the built-in default) and nodes, the rule line,
// look, skills, MCP servers and remote servers, and (members) permission mode. Emits patches; the page keeps the draft.
import { $t } from "@/i18n";
import { MoreHorizontal } from "lucide-vue-next";
import { computed, ref } from "vue";
import { useMcpServers, useServers, useSkills } from "@/api/queries";
import type { RoleView } from "@/api/views";
import DropdownMenu from "@/components/common/DropdownMenu.vue";
import type { OfficeLayout } from "@/office";
import { canHaveServers, canHaveSkills, countText, isReadOnly, LEVEL, readOnlyCaveat, roleName, ruleText } from "@/lib/roles";
import { endpoint } from "@/lib/servers";
import { modelOf, modelPatch, roleRuntimes, runtimeLabel, runtimesFor, runtimesPatch, type Runtime } from "@/lib/runtimes";
import { toast } from "@/lib/toast";
import CommandEditor from "./CommandEditor.vue";
import LookEditor from "./LookEditor.vue";
import NodePicker from "./NodePicker.vue";
import PermissionField from "./PermissionField.vue";
import RoleDialog from "./RoleDialog.vue";
import CapsPicker, { type Choice } from "./CapsPicker.vue";
import RoleModelSelect from "./RoleModelSelect.vue";

const props = defineProps<{ role: RoleView; layout: OfficeLayout; roles?: RoleView[] }>();
const emit = defineEmits<{ change: [patch: Partial<RoleView>]; remove: [] }>();
const level = computed(() => LEVEL[props.role.tier]);
const editing = ref(false);
const COMMANDS: Record<string, () => void> = { edit: () => (editing.value = true), remove: () => emit("remove") };
const member = computed(() => props.role.tier === "member");
const runtimeList = computed(() => roleRuntimes(props.role));
const skills = useSkills();
const mcp = useMcpServers();
const servers = useServers();
const serverChoices = computed<Choice[]>(() => (servers.data.value ?? []).map((s) => ({ name: s.name, description: endpoint(s), icon: "" })));
const showServers = computed(() => canHaveServers(props.role) || (props.role.servers ?? []).length > 0);
const skillChoices = computed<Choice[]>(() => (skills.data.value?.skills ?? []).map((s) => ({ name: s.name, description: s.description, icon: s.icon, builtin: s.builtin })));
const mcpChoices = computed<Choice[]>(() =>
  (mcp.data.value?.servers ?? []).map((m) => ({ name: m.name, description: m.description, icon: m.icon, note: m.read_only ? $t("只读") : $t("可写") })),
);
/** Members only (the others run on Claude Code): several agents, each new session takes the one with the lowest load (quota used plus live sessions), so they share the work; each keeps its own model. */
function setRuntimes(list: Runtime[]) {
  if (!member.value) return;
  const patch = runtimesPatch(props.role, list);
  if (!patch) return toast.info($t("至少选一种 agent"));
  emit("change", patch);
}
function save(r: RoleView) {
  emit("change", r);
  editing.value = false;
}
</script>

<template>
  <article class="flex flex-col gap-3.5 rounded-[14px] border bg-panel p-[18px]">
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
    <div class="grid grid-cols-1 gap-2.5 text-[13px] min-[480px]:grid-cols-[8rem_minmax(0,1.25fr)_minmax(0,1fr)]">
      <span class="flex min-w-0 flex-col gap-1">
        <span class="text-xs text-muted-foreground">agent</span>
        <el-select :model-value="runtimeList" multiple :disabled="!member" class="at-select-36 at-text-13" aria-label="agent" @update:model-value="setRuntimes">
          <el-option v-for="r in runtimesFor(role.tier)" :key="r.id" :value="r.id" :label="r.label" />
        </el-select>
        <span v-if="runtimeList.length > 1" class="text-[11px] leading-4 text-muted-foreground">{{ $t("新会话按用量和会话数在几种 agent 间分摊") }}</span>
      </span>
      <span class="flex min-w-0 flex-col gap-1">
        <span class="text-xs text-muted-foreground">{{ $t("模型") }}</span>
        <span v-for="rt in runtimeList" :key="rt" class="flex min-w-0 flex-col gap-0.5">
          <span v-if="runtimeList.length > 1" class="text-[11px] text-muted-foreground">{{ runtimeLabel(rt) }}</span>
          <RoleModelSelect :runtime="rt" :roles="roles" :model-value="modelOf(role, rt)" @update:model-value="(model: string) => emit('change', modelPatch(role, rt, model))" />
        </span>
      </span>
      <span class="flex min-w-0 flex-col gap-1">
        <span class="text-xs text-muted-foreground">{{ $t("可用节点") }}</span>
        <NodePicker :model-value="role.node_ids ?? []" @update:model-value="(ids: string[]) => emit('change', { node_ids: ids })" />
      </span>
    </div>
    <span class="rounded-lg bg-background px-2.5 py-2 text-xs leading-[19px] text-[#4A4843]">{{ ruleText(role) }}</span>
    <span v-if="readOnlyCaveat(role)" class="rounded-lg bg-[hsl(var(--warn)/0.12)] px-2.5 py-2 text-xs leading-[19px] text-[hsl(var(--warn))]" data-readonly-caveat>{{ readOnlyCaveat(role) }}</span>
    <LookEditor :role="role" :layout="layout" @change="(look) => emit('change', { look })" />
    <template v-if="canHaveSkills(role)">
      <CapsPicker :label="$t('技能')" :choices="skillChoices" :empty="$t('技能库是空的')" :model-value="role.skills ?? []" @update:model-value="(skills: string[]) => emit('change', { skills })" />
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
  </article>
</template>
