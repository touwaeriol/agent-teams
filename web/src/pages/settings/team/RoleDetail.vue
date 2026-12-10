<script setup lang="ts">
// One role's settings (#157), the side panel beside the list (full screen on a phone): a header (the role's look, name,
// tier, edited dot, 删除岗位, close) inside the look area (the figure large, palette, outfit, accessory, random; it folds
// into a small title bar once scrolled away), section tabs that jump, then 基本信息 → Agent 方案 → 自动压缩 → 服务器 → 技能 →
// MCP → 工具 → 权限 → 高级 (folded: max turns, Codex sandbox, task kinds, what compaction keeps, commands).
// Every edit is a patch of the page's draft; the floating bar saves them all.
import { $t } from "@/i18n";
import { MoreHorizontal, X } from "lucide-vue-next";
import { computed, onBeforeUnmount, onMounted, ref } from "vue";
import { useMcpServers, useNodes, useRuntimeCaps, useServers, useSkills } from "@/api/queries";
import type { RoleDefaults, RoleView } from "@/api/views";
import Disclosure from "@/components/common/Disclosure.vue";
import DropdownMenu from "@/components/common/DropdownMenu.vue";
import Field from "@/components/common/Field.vue";
import IconButton from "@/components/common/IconButton.vue";
import TagInput from "@/components/common/TagInput.vue";
import type { OfficeLayout } from "@/office";
import { DRAG_NOTE, roleAgents, type RoleAgent } from "@/lib/agents";
import { noNativeSkills } from "@/lib/builtinTools";
import { canWrite, isBuiltinRole, isPlatformOnly, isReadOnly, LEVEL, maxTurnsProblems, roleName, ruleText, runtimeCaveat } from "@/lib/roles";
import { serverNote, toolsRisk } from "@/lib/roleRisk";
import { roleRuntimes } from "@/lib/runtimes";
import { endpoint } from "@/lib/servers";
import AgentPlanList from "./AgentPlanList.vue";
import BuiltinToolsField from "./BuiltinToolsField.vue";
import CapsPicker, { type Choice } from "./CapsPicker.vue";
import CommandEditor from "./CommandEditor.vue";
import CompactField from "./CompactField.vue";
import LookEditor from "./LookEditor.vue";
import NumberInput from "./NumberInput.vue";
import PermissionField from "./PermissionField.vue";
import LookStage from "./LookStage.vue";
import RoleAvatar from "./RoleAvatar.vue";
import { roleReadiness } from "./team";

/** agentErrors: the server's problems with the role's agents by row (agentFieldErrors); errors: with its other fields. */
const props = defineProps<{
  role: RoleView;
  roles: RoleView[];
  layout: OfficeLayout;
  defaults: RoleDefaults;
  windows?: Record<string, number> | null;
  agentErrors?: Map<number, string[]>;
  errors?: string[];
  dirty?: boolean;
  /** Full screen on a phone: no close button (the page's back button closes it). */
  phone?: boolean;
}>();
const emit = defineEmits<{ change: [patch: Partial<RoleView>]; remove: []; close: [] }>();
const set = (patch: Partial<RoleView>) => emit("change", patch);
const level = computed(() => LEVEL[props.role.tier]);
const member = computed(() => props.role.tier === "member");
const nodes = useNodes();
const ready = computed(() => roleReadiness(props.role, Array.isArray(nodes.data.value) ? nodes.data.value : null));
const plans = computed(() => roleAgents(props.role));
const enabled = computed(() => plans.value.filter((a) => a.enabled).length);

const skills = useSkills();
const caps = useRuntimeCaps();
const skillGaps = computed(() => noNativeSkills(props.role, caps.value).join(" / "));
const mcp = useMcpServers();
const servers = useServers();
const serverChoices = computed<Choice[]>(() => (servers.data.value ?? []).map((s) => ({ name: s.name, description: endpoint(s), icon: "" })));
const skillChoices = computed<Choice[]>(() => (skills.data.value?.skills ?? []).map((s) => ({ name: s.name, description: s.description, icon: s.icon, builtin: s.builtin })));
const mcpChoices = computed<Choice[]>(() =>
  (mcp.data.value?.servers ?? []).map((m) => ({ name: m.name, description: m.description, icon: m.icon, note: m.read_only ? $t("只读") : $t("可写") })),
);

const SECTIONS = [
  { id: "basic", label: $t("基本信息") },
  { id: "agents", label: $t("Agent 方案") },
  { id: "compact", label: $t("自动压缩") },
  { id: "servers", label: $t("服务器") },
  { id: "skills", label: $t("技能") },
  { id: "mcp", label: $t("MCP") },
  { id: "tools", label: $t("工具") },
  { id: "permission", label: $t("权限") },
  { id: "advanced", label: $t("高级") },
] as const;
const root = ref<HTMLElement | null>(null);
// The look area folds into a small title bar once scrolled out of view.
const hero = ref<HTMLElement | null>(null);
const collapsed = ref(false);
let watcher: IntersectionObserver | null = null;
onMounted(() => {
  if (typeof IntersectionObserver === "undefined" || !hero.value) return;
  watcher = new IntersectionObserver(([e]) => (collapsed.value = !!e && !e.isIntersecting));
  watcher.observe(hero.value);
});
onBeforeUnmount(() => watcher?.disconnect());
const current = ref<string>("basic");
function jump(id: string) {
  current.value = id;
  root.value?.querySelector(`[data-section='${id}']`)?.scrollIntoView({ block: "start", behavior: "smooth" });
}
const COMMANDS: Record<string, () => void> = { remove: () => emit("remove") };
const SWITCH = "flex items-center justify-between gap-3 rounded-lg border px-3 py-2 text-[13px]";
const H = "text-[13px] font-semibold";
const NOTE = "text-xs leading-[19px] text-muted-foreground";
const WARN = "rounded-lg bg-[hsl(var(--warn)/0.12)] px-2.5 py-2 text-xs leading-[19px] text-[hsl(var(--warn))]";
</script>

<template>
  <article ref="root" class="flex min-w-0 flex-col bg-panel" :aria-label="roleName(role)" data-role-detail>
    <header ref="hero" class="flex gap-4 border-b bg-gradient-to-b from-[#FBF8F3] to-panel px-5 py-4 single:gap-3 single:px-4 dark:from-raised/40" data-look-area>
      <LookStage :role="role" :layout="layout" :scale="phone ? 4 : 5" class="w-[150px] self-start single:w-[116px]" />
      <div class="flex min-w-0 flex-1 flex-col gap-2">
        <span class="flex items-start gap-1">
          <span class="flex min-w-0 flex-1 flex-col gap-0.5">
            <span class="flex min-w-0 items-center gap-2">
              <span class="truncate text-base font-semibold">{{ roleName(role) }}</span>
              <span class="shrink-0 rounded-full px-2 py-0.5 text-[11px]" :style="{ background: level.bg, color: level.fg }">{{ level.label }}</span>
              <span v-if="dirty" class="size-1.5 shrink-0 rounded-full bg-brand" :title="$t('未保存')" />
            </span>
            <span class="truncate text-xs text-muted-foreground">
              <span class="at-mono">{{ role.role }}</span> · {{ $t("{on}/{n} 方案启用", { on: enabled, n: plans.length }) }}<template v-if="ready"> · {{ $t("{ready}/{total} 节点就绪", ready) }}</template>
            </span>
          </span>
          <DropdownMenu placement="bottom-end" @command="(c: string) => COMMANDS[c]?.()">
            <button type="button" :aria-label="$t('{role} 的菜单', { role: roleName(role) })" class="flex size-8 items-center justify-center rounded-lg text-muted-foreground hover:bg-raised">
              <MoreHorizontal class="size-4" />
            </button>
            <template #menu>
              <el-dropdown-item command="remove" class="is-destructive" :disabled="isBuiltinRole(role)" :title="isBuiltinRole(role) ? $t('内置岗位不能删除') : undefined" data-remove-role>{{ $t("删除岗位") }}</el-dropdown-item>
            </template>
          </DropdownMenu>
          <IconButton v-if="!phone" :label="$t('关闭')" @click="emit('close')"><X /></IconButton>
        </span>
        <LookEditor :role="role" :layout="layout" @change="(look) => set({ look })" />
      </div>
    </header>
    <div class="sticky top-0 z-10 bg-panel">
      <div v-if="collapsed" class="flex items-center gap-2.5 border-b px-5 py-2 single:px-4" data-look-collapsed>
        <RoleAvatar :role="role" :layout="layout" :size="30" />
        <span class="truncate text-sm font-semibold">{{ roleName(role) }}</span>
        <span class="shrink-0 rounded-full px-2 py-0.5 text-[11px]" :style="{ background: level.bg, color: level.fg }">{{ level.label }}</span>
        <span v-if="dirty" class="size-1.5 shrink-0 rounded-full bg-brand" />
        <span class="at-mono truncate text-xs text-muted-foreground">{{ role.role }}</span>
        <IconButton v-if="!phone" class="ml-auto" :label="$t('关闭')" @click="emit('close')"><X /></IconButton>
      </div>
      <nav class="flex gap-1 overflow-x-auto border-b px-4 py-2 single:px-3" :aria-label="$t('岗位设置分区')">
        <button
          v-for="s in SECTIONS"
          :key="s.id"
          type="button"
          :aria-current="current === s.id || undefined"
          :class="['h-7 shrink-0 rounded-full px-2.5 text-xs transition-colors', current === s.id ? 'bg-raised font-medium text-foreground' : 'text-muted-foreground hover:bg-raised/60']"
          @click="jump(s.id)"
        >{{ s.label }}</button>
      </nav>
    </div>
    <ul v-if="errors?.length" class="mx-5 mt-3 flex flex-col gap-0.5 rounded-lg bg-bad/10 px-2.5 py-2 text-xs leading-[19px] text-bad" role="alert" data-role-errors>
      <li v-for="e in errors" :key="e">{{ e }}</li>
    </ul>
    <div class="flex flex-col divide-y px-5 single:px-4 [&>section]:flex [&>section]:scroll-mt-28 [&>section]:flex-col [&>section]:gap-3 [&>section]:py-4">
      <section data-section="basic">
        <h3 :class="H">{{ $t("基本信息") }}</h3>
        <div class="grid gap-3 sm:grid-cols-2">
          <Field v-slot="{ id }" :label="$t('名称')"><el-input :id="id" :model-value="role.title" @update:model-value="(title: string) => set({ title })" /></Field>
          <Field v-slot="{ id }" :label="$t('岗位键')" :hint="$t('小写字母、数字和 -，成员编号用它（dev-1）')">
            <el-input :id="id" :model-value="role.role" :disabled="!member" class="at-mono" @update:model-value="(v: string) => set({ role: v.trim() })" />
          </Field>
        </div>
        <Field v-slot="{ id }" :label="$t('职责说明')"><el-input :id="id" :model-value="role.description" type="textarea" :autosize="{ minRows: 2, maxRows: 6 }" @update:model-value="(description: string) => set({ description })" /></Field>
        <Field v-slot="{ id }" :label="$t('指令')" :hint="$t('开工时写进系统提示')"><el-input :id="id" :model-value="role.instructions" type="textarea" :autosize="{ minRows: 3, maxRows: 12 }" @update:model-value="(instructions: string) => set({ instructions })" /></Field>
      </section>
      <section data-section="agents">
        <span class="flex flex-wrap items-baseline justify-between gap-2">
          <h3 :class="H">{{ $t("Agent 方案") }}</h3>
          <span class="text-xs text-muted-foreground" data-agent-drag-note>{{ DRAG_NOTE }}</span>
        </span>
        <AgentPlanList :role="role" :roles="roles" :errors="agentErrors" @change="(agents: RoleAgent[]) => set({ agents })" />
      </section>
      <section data-section="compact">
        <span class="flex items-center gap-2">
          <h3 :class="H">{{ $t("上下文自动压缩阈值") }}</h3>
          <span class="rounded-full bg-raised px-2 py-px text-[11px] text-muted-foreground">{{ role.compact_at_tokens == null ? $t("继承中") : $t("已覆盖") }}</span>
        </span>
        <CompactField :role="role" :defaults="defaults" :windows="windows" @change="set" />
      </section>
      <section data-section="servers">
        <h3 :class="H">{{ $t("服务器") }}</h3>
        <CapsPicker class="!border-t-0 !pt-0" :label="$t('ssh 经主节点网关')" :choices="serverChoices" :empty="$t('还没有服务器')" :model-value="role.servers ?? []" @update:model-value="(v: string[]) => set({ servers: v })" />
        <span v-if="(role.servers ?? []).length && serverNote(role)" class="text-xs text-warn" data-server-note>{{ serverNote(role) }}</span>
      </section>
      <section data-section="skills">
        <h3 :class="H">{{ $t("技能") }}</h3>
        <CapsPicker class="!border-t-0 !pt-0" label="" :choices="skillChoices" :empty="$t('技能库是空的')" :model-value="role.skills ?? []" @update:model-value="(v: string[]) => set({ skills: v })" />
        <span v-if="skillGaps && (role.skills ?? []).length" class="text-xs text-warn" data-skill-gap>{{ $t("{list} 不支持原生加载技能", { list: skillGaps }) }}</span>
      </section>
      <section data-section="mcp">
        <h3 :class="H">{{ $t("MCP") }}</h3>
        <CapsPicker class="!border-t-0 !pt-0" label="" :choices="mcpChoices" :empty="$t('还没有 MCP 服务器')" :model-value="role.mcp_servers ?? []" @update:model-value="(v: string[]) => set({ mcp_servers: v })" />
        <span v-if="isReadOnly(role) && (role.mcp_servers ?? []).length" :class="NOTE">{{ $t("只读岗位只会拿到标了只读的 MCP 服务器。") }}</span>
      </section>
      <section data-section="tools">
        <h3 :class="H">{{ $t("工具") }}</h3>
        <BuiltinToolsField :model-value="role" @update:model-value="(r: RoleView) => set({ builtin_tools: r.builtin_tools })" />
        <div class="grid gap-3 sm:grid-cols-2">
          <Field v-slot="{ id }" :label="$t('允许的工具')">
            <TagInput :id="id" :model-value="role.allowed_tools ?? []" placeholder="Bash(git *)" @update:model-value="(v: string[]) => set({ allowed_tools: v })" />
          </Field>
          <Field v-slot="{ id }" :label="$t('禁用的工具')">
            <TagInput :id="id" :model-value="role.disallowed_tools ?? []" @update:model-value="(v: string[]) => set({ disallowed_tools: v })" />
          </Field>
        </div>
      </section>
      <section data-section="permission">
        <h3 :class="H">{{ $t("权限") }}</h3>
        <PermissionField v-if="canWrite(role)" class="!border-t-0 !pt-0" :role="role" @change="set" />
        <div class="grid gap-2 sm:grid-cols-2">
          <label :class="SWITCH" data-switch="read_only">
            {{ $t("只读（不改代码）") }}
            <el-switch :model-value="isReadOnly(role)" @update:model-value="(v: string | number | boolean) => set({ read_only: Boolean(v) })" />
          </label>
          <label :class="SWITCH" data-switch="platform_only">
            {{ $t("只用平台工具") }}
            <el-switch :model-value="isPlatformOnly(role)" @update:model-value="(v: string | number | boolean) => set({ platform_only: Boolean(v) })" />
          </label>
          <label :class="SWITCH" data-switch="can_delegate">
            {{ $t("可以给别人派活") }}
            <el-switch :model-value="role.can_delegate" @update:model-value="(v: string | number | boolean) => set({ can_delegate: Boolean(v) })" />
          </label>
        </div>
        <p :class="NOTE">{{ ruleText(role) }}</p>
        <p :class="NOTE">{{ $t("只读：能看代码，不能改文件，也执行不了 ssh。只用平台工具：没有内置的文件和命令工具，不拿仓库凭证。") }}</p>
        <p v-if="toolsRisk(role)" class="text-xs leading-[19px] text-warn" data-risk-tools>{{ toolsRisk(role) }}</p>
        <p v-if="runtimeCaveat(role)" :class="WARN" data-readonly-caveat>{{ runtimeCaveat(role) }}</p>
      </section>
      <section data-section="advanced">
        <Disclosure :summary="$t('高级选项：最多回合数 · Codex 沙箱 · 压缩时保留 · 斜杠命令')">
          <div class="grid gap-3 sm:grid-cols-2">
            <Field v-slot="{ id }" :label="$t('最多回合数')">
              <NumberInput :id="id" :model-value="role.max_turns" :placeholder="$t('运行时默认')" @update:model-value="(v) => set({ max_turns: v })" />
              <p v-for="p in maxTurnsProblems(role)" :key="p" class="text-[12px] text-destructive" role="alert">{{ p }}</p>
            </Field>
            <Field v-if="roleRuntimes(role).includes('codex')" v-slot="{ id }" :label="$t('Codex 沙箱')">
              <el-select :id="id" :model-value="role.sandbox || 'workspace-write'" @update:model-value="(v: string) => set({ sandbox: v })">
                <el-option v-for="s in ['read-only', 'workspace-write', 'danger-full-access']" :key="s" :value="s" :label="s" />
              </el-select>
            </Field>
            <Field v-if="member" v-slot="{ id }" :label="$t('可领的任务类型')" :hint="$t('回车添加，例如 dev、test')">
              <TagInput :id="id" :model-value="role.task_kinds ?? []" @update:model-value="(v: string[]) => set({ task_kinds: v })" />
            </Field>
          </div>
          <Field v-slot="{ id }" :label="$t('压缩时要保留什么')" :hint="$t('拼进压缩指令，例如任务 id、分支、改过的文件、没做完的事')">
            <el-input :id="id" :model-value="role.compact_focus" type="textarea" :autosize="{ minRows: 2, maxRows: 6 }" @update:model-value="(compact_focus: string) => set({ compact_focus })" />
          </Field>
          <CommandEditor :role="role" @change="set" />
        </Disclosure>
      </section>
    </div>
  </article>
</template>
