<script setup lang="ts">
// 团队岗位: role templates (coordinator → lead → members) edited as one draft and saved together,
// presets, a YAML view, then the skill and plugin libraries. Each role names its model by hand.
import Card from "@/components/app/Card.vue";
import { $t, serverText } from "@/i18n";
import { computed, ref, watch } from "vue";
import { roles as roleActions } from "@/api/actions";
import { ApiError } from "@/api/client";
import { useAction } from "@/api/mutations";
import { useQueryClient } from "@tanstack/vue-query";
import { conversationModels, keys, useRoles } from "@/api/queries";
import type { RoleView } from "@/api/views";
import { useOfficeLayout } from "@/components/app/avatar/layout";
import Callout from "@/components/common/Callout.vue";
import ConfirmAction from "@/components/common/ConfirmAction.vue";
import Loading from "@/components/common/Loading.vue";
import Spinner from "@/components/common/Spinner.vue";
import ApplyRoleServers from "@/components/app/servers/ApplyRoleServers.vue";
import ScrollPage from "@/components/shell/ScrollPage.vue";
import { agentFieldErrors } from "@/lib/agents";
import { fromPreset, LEVEL, newRole, roleErrors, roleProblems, sortRoles } from "@/lib/roles";
import PresetMenu from "./team/PresetMenu.vue";
import RoleCard from "./team/RoleCard.vue";
import { useLeaveGuard } from "./team/leaveGuard";
import { isDirty, ordered, patchAt, removeAt } from "./team/team";
import YamlEditor from "./team/YamlEditor.vue";

const roles = useRoles();
const yaml = ref(false);
// base: the server's list the draft started from. A refetch (window focus, another observer, a
// save elsewhere) moves both only while the draft has no edits of its own, never over them.
const base = ref<RoleView[]>([]);
const draft = ref<RoleView[] | null>(null);
const dirty = computed(() => draft.value !== null && isDirty(draft.value, base.value));
const restart = (list: RoleView[]) => (draft.value = base.value = sortRoles(list));
watch(() => roles.data.value, (d) => d && !dirty.value && restart(d.roles ?? []), { immediate: true });
const discard = () => restart(roles.data.value?.roles ?? base.value);
const client = useQueryClient();
// The draft starts again from the PUT's answer (not a later refetch): the server derived the legacy
// fields from the agents, and a draft with stale ones would read as an older client's edit next
// time (roles.LegacyEdit) and lose the agents. Saving also brings the coordinators' and the open
// threads' leads' models in line: refresh what the chat boxes show.
const save = useAction(() => roleActions.save(ordered(draft.value ?? [])), {
  success: $t("岗位模板已保存"),
  onSuccess: (body) => {
    restart(body.roles ?? []);
    client.setQueryData(keys.roles, body);
    void client.invalidateQueries({ queryKey: keys.rolesYaml });
    void client.invalidateQueries(conversationModels);
  },
});
// The server's problems, on their role's card (its agents' on their rows) by index, the rest on top,
// until the draft changes: a removed, moved or added row or role would put them on another.
const fieldErrors = computed(() => (save.error.value instanceof ApiError ? save.error.value.fields : []));
const errors = computed(() => roleErrors(fieldErrors.value));
watch(draft, () => save.error.value && save.reset());
const layout = useOfficeLayout();
const problems = computed(() => roleProblems(draft.value ?? []));
const canSave = computed(() => dirty.value && problems.value.length === 0 && !save.isPending.value);
const { asking, leave } = useLeaveGuard(dirty);
const warnings = computed(() => roles.data.value?.warnings ?? []);
const list = () => draft.value ?? [];

const setRole = (i: number, patch: Partial<RoleView>) => (draft.value = patchAt(list(), i, patch));
const removeRole = (i: number) => (draft.value = removeAt(list(), i));
const addPreset = (p: RoleView) => (draft.value = [...list(), fromPreset(list(), p)]);
function add() {
  const colors = layout.value.looks.colors;
  draft.value = [...list(), newRole(list(), colors[list().length % colors.length] ?? "#4C7BD0")];
}
const PILL = "rounded-full px-2.5 py-1";
</script>

<template>
  <ScrollPage :title="$t('团队岗位')">
  <Loading v-if="!draft" class="flex-1" />
  <main v-else class="at-settings px-4 pb-14 pt-4 sm:px-8 sm:pt-8">
    <div class="flex w-full flex-col gap-5">
      <header class="flex flex-wrap items-end justify-between gap-3">
        <div class="flex items-start gap-1">
          <div class="flex flex-col gap-1.5">
            <h1 class="text-2xl font-semibold single:hidden">{{ $t("团队岗位") }}</h1>
            <p class="max-w-[640px] text-[13px] leading-[22px] text-muted-foreground">{{ $t("每个项目有一个项目统筹；每开一个讨论串配一个组长；下面的岗位是子代理定义，组长按需启动，每次独立运行。") }}</p>
          </div>
        </div>
        <div class="flex flex-wrap gap-2">
          <ApplyRoleServers :disabled="dirty" />
          <el-button text class="!ml-0 h-[38px]" @click="yaml = !yaml">{{ yaml ? $t("卡片视图") : "YAML" }}</el-button>
          <template v-if="!yaml">
            <PresetMenu @pick="addPreset" />
            <el-button class="!ml-0 h-[38px]" @click="add">{{ $t("添加岗位") }}</el-button>
            <el-button type="primary" class="!ml-0 h-[38px]" :disabled="!canSave" @click="save.mutate()">
              <Spinner v-if="save.isPending.value" /> {{ $t("保存") }}
            </el-button>
          </template>
        </div>
      </header>
      <Card class="flex-row flex-wrap items-center gap-2 rounded-xl px-3.5 py-3 text-[13px]">
        <span class="font-semibold">{{ $t("层级") }}</span>
        <span :class="PILL" :style="{ background: LEVEL.coordinator.bg, color: LEVEL.coordinator.fg }">{{ $t("项目统筹 · 每项目 1 个") }}</span>
        <span class="text-[#8A877F]">→</span>
        <span :class="PILL" :style="{ background: LEVEL.lead.bg, color: LEVEL.lead.fg }">{{ $t("组长 · 每讨论串 1 个") }}</span>
        <span class="text-[#8A877F]">→</span>
        <span :class="PILL" :style="{ background: LEVEL.member.bg, color: LEVEL.member.fg }">{{ $t("岗位 · 子代理定义") }}</span>
        <span class="basis-full text-xs text-muted-foreground">{{ $t("组长按需从岗位定义启动子代理，每次一个独立 run，可同时运行多个。") }}</span>
      </Card>
      <Callout v-for="w in warnings" :key="`${w.role}-${w.message}`" tone="warn">{{ w.role ? `${w.role}：` : "" }}{{ serverText(w.text, w.message) }}</Callout>
      <Callout v-if="dirty && problems.length > 0" tone="warn">{{ problems.join("；") }}</Callout>
      <Callout v-if="errors.other.length > 0" tone="bad" role="alert" data-save-errors>{{ errors.other.join("；") }}</Callout>
      <YamlEditor v-if="yaml" />
      <div v-else class="grid grid-cols-1 gap-3.5 lg:grid-cols-2">
        <RoleCard
          v-for="(r, i) in draft"
          :key="r.id || `new-${i}`"
          :role="r"
          :roles="draft"
          :layout="layout"
          :agent-errors="agentFieldErrors(fieldErrors, i)"
          :errors="errors.roles.get(i)"
          @change="(p) => setRole(i, p)" @remove="removeRole(i)" />
      </div>
    </div>
    <!-- Floats over the page wherever it is scrolled to: 确定 in a role's dialog only changes the draft. -->
    <div
      v-if="dirty && !yaml"
      class="fixed bottom-[calc(env(safe-area-inset-bottom)+1rem)] right-4 z-30 flex items-center gap-2 rounded-full border bg-popover py-1.5 pl-4 pr-1.5 text-[13px] shadow-lg"
      role="status"
      data-unsaved
    >
      <span>{{ $t("有未保存的更改") }}</span>
      <el-button text size="small" class="!ml-0" @click="discard">{{ $t("放弃") }}</el-button>
      <el-button type="primary" size="small" round class="!ml-0" :disabled="!canSave" @click="save.mutate()">
        <Spinner v-if="save.isPending.value" /> {{ $t("保存") }}
      </el-button>
    </div>
    <ConfirmAction v-model:open="asking" :title="$t('放弃未保存的更改？')" :description="$t('岗位的改动还没有保存，离开这个页面就没了。')" :confirm-label="$t('放弃更改')" @confirm="discard(); leave()" />
  </main>
  </ScrollPage>
</template>
