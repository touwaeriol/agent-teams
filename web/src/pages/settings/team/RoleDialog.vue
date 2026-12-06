<script setup lang="ts">
// 编辑详情: the role template's other fields (type, model and nodes are on the card). Edits a copy taken when the dialog opens; 确定 hands
// the copy back (the page saves all roles together). Every role has the same switches; only the key, the
// headcount and the task kinds are a member's.
import { $t } from "@/i18n";
import { computed, ref, watch } from "vue";
import { useRoles } from "@/api/queries";
import type { RoleView } from "@/api/views";
import Field from "@/components/common/Field.vue";
import FormDialog from "@/components/common/FormDialog.vue";
import TagInput from "@/components/common/TagInput.vue";
import { DEFAULT_MAX_COUNT, isPlatformOnly, isReadOnly, runtimeCaveat, roleName } from "@/lib/roles";
import { toolsRisk } from "@/lib/roleRisk";
import { roleRuntimes } from "@/lib/runtimes";
import BuiltinToolsField from "./BuiltinToolsField.vue";
import ContextFields from "./ContextFields.vue";

const props = defineProps<{ role: RoleView }>();
const open = defineModel<boolean>("open", { required: true });
const emit = defineEmits<{ save: [role: RoleView] }>();
const copy = () => JSON.parse(JSON.stringify(props.role)) as RoleView;
const d = ref<RoleView>(copy());
watch(open, (o) => o && (d.value = copy()));
const member = computed(() => d.value.tier === "member");
const readOnly = computed(() => isReadOnly(d.value));
const platformOnly = computed(() => isPlatformOnly(d.value));
const SWITCH = "flex items-center justify-between gap-3 self-end rounded-lg border px-3 py-2 text-[13px]";
const num = (v: string) => (v === "" ? null : Number(v));
// The platform's headcount limit from the page's GET /api/roles (cached, no extra request); 0 = no limit.
const roles = useRoles();
const maxCount = computed(() => roles.data.value?.max_count ?? DEFAULT_MAX_COUNT);
</script>

<template>
  <FormDialog v-model:open="open" :title="$t('编辑 {role}', { role: roleName(role) })" :submit-label="$t('确定')" width="42rem" class="max-h-[90vh] max-w-2xl overflow-y-auto" @submit="emit('save', d)">
    <div class="grid gap-3 sm:grid-cols-2">
      <Field v-slot="{ id }" :label="$t('名称')"><el-input :id="id" v-model="d.title" /></Field>
      <Field v-slot="{ id }" :label="$t('岗位键')" :hint="$t('小写字母、数字和 -，成员编号用它（dev-1）')">
        <el-input :id="id" :model-value="d.role" :disabled="!member" class="at-mono" @update:model-value="(v: string) => (d.role = v.trim())" />
      </Field>
      <Field v-if="member" v-slot="{ id }" :label="$t('项目编制（人数）')" :hint="$t('每个项目按这个人数配成员，所有讨论串共用')">
        <el-input :id="id" type="number" :min="1" :max="maxCount || undefined" :model-value="String(d.count)" @update:model-value="(v: string) => (d.count = Number(v))" />
      </Field>
      <Field v-slot="{ id }" :label="$t('思考强度（effort）')">
        <el-input :id="id" :model-value="d.effort" :placeholder="$t('例如 high')" @update:model-value="(v: string) => (d.effort = v.trim())" />
      </Field>
      <Field v-slot="{ id }" :label="$t('最多回合数')">
        <el-input :id="id" type="number" :min="1" :model-value="d.max_turns == null ? '' : String(d.max_turns)" @update:model-value="(v: string) => (d.max_turns = num(v))" />
      </Field>
    </div>
    <Field v-slot="{ id }" :label="$t('职责说明')"><el-input :id="id" v-model="d.description" type="textarea" :rows="2" /></Field>
    <Field v-slot="{ id }" :label="$t('指令')" :hint="$t('开工时写进系统提示')"><el-input :id="id" v-model="d.instructions" type="textarea" :rows="4" /></Field>
    <ContextFields v-model="d" />
    <BuiltinToolsField v-model="d" />
    <div class="grid gap-3 sm:grid-cols-2">
      <Field v-if="roleRuntimes(d).includes('codex')" v-slot="{ id }" :label="$t('Codex 沙箱')">
        <el-select :id="id" :model-value="d.sandbox || 'workspace-write'" @update:model-value="(v: string) => (d.sandbox = v)">
          <el-option v-for="s in ['read-only', 'workspace-write', 'danger-full-access']" :key="s" :value="s" :label="s" />
        </el-select>
      </Field>
      <Field v-if="member" v-slot="{ id }" :label="$t('可领的任务类型')" :hint="$t('回车添加，例如 dev、test')">
        <TagInput :id="id" :model-value="d.task_kinds ?? []" @update:model-value="(v: string[]) => (d.task_kinds = v)" />
      </Field>
      <Field v-slot="{ id }" :label="$t('允许的工具')">
        <TagInput :id="id" :model-value="d.allowed_tools ?? []" placeholder="Bash(git *)" @update:model-value="(v: string[]) => (d.allowed_tools = v)" />
      </Field>
      <Field v-slot="{ id }" :label="$t('禁用的工具')">
        <TagInput :id="id" :model-value="d.disallowed_tools ?? []" @update:model-value="(v: string[]) => (d.disallowed_tools = v)" />
      </Field>
      <label :class="SWITCH" data-switch="read_only">
        {{ $t("只读（不改代码）") }}
        <el-switch :model-value="readOnly" @update:model-value="(v: string | number | boolean) => (d.read_only = Boolean(v))" />
      </label>
      <label :class="SWITCH" data-switch="platform_only">
        {{ $t("只用平台工具") }}
        <el-switch :model-value="platformOnly" @update:model-value="(v: string | number | boolean) => (d.platform_only = Boolean(v))" />
      </label>
      <label :class="SWITCH">
        {{ $t("可以给别人派活") }}
        <el-switch v-model="d.can_delegate" />
      </label>
      <p class="text-xs leading-[19px] text-muted-foreground sm:col-span-2">{{ $t("只读：能看代码，不能改文件，也执行不了 ssh。只用平台工具：没有内置的文件和命令工具，不拿仓库凭证。") }}</p>
      <p v-if="toolsRisk(d)" class="text-xs leading-[19px] text-warn sm:col-span-2" data-risk-tools>{{ toolsRisk(d) }}</p>
      <p v-if="runtimeCaveat(d)" class="text-xs leading-[19px] text-[hsl(var(--warn))] sm:col-span-2" data-readonly-caveat>{{ runtimeCaveat(d) }}</p>
    </div>
  </FormDialog>
</template>
