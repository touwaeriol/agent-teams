<script setup lang="ts">
// 团队岗位 (#157): the team default compaction threshold, the roles as a compact list and the open role's settings in
// a side panel (full screen on a phone, ?role=<index>), presets and a YAML view. Roles and the team default are one
// draft saved together by the floating bar (one PUT /api/roles).
import Card from "@/components/app/Card.vue";
import { $t, serverText } from "@/i18n";
import { ArrowLeft, Plus } from "lucide-vue-next";
import { computed, ref, watch } from "vue";
import { useRoute, useRouter } from "vue-router";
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
import ApplyRoleServers from "@/components/app/servers/ApplyRoleServers.vue";
import ScrollPage from "@/components/shell/ScrollPage.vue";
import { safeSettingsReturn } from "@/design/settings/state";
import { agentFieldErrors } from "@/lib/agents";
import { goBack, goBackIf } from "@/lib/back";
import { compactProblem } from "@/lib/compact";
import { usePane } from "@/lib/layout";
import { fromPreset, newRole, roleErrors, roleName, roleProblems } from "@/lib/roles";
import PresetMenu from "./team/PresetMenu.vue";
import RoleDetail from "./team/RoleDetail.vue";
import RoleList, { type ListMode } from "./team/RoleList.vue";
import SaveBar from "./team/SaveBar.vue";
import TeamDefaults from "./team/TeamDefaults.vue";
import { useLeaveGuard } from "./team/leaveGuard";
import { changeCount, changedRoles, isDirty, ordered, patchAt, removeAt, selectedIndex, teamOf, type TeamDraft } from "./team/team";
import YamlEditor from "./team/YamlEditor.vue";

const roles = useRoles();
const yaml = ref(false);
// base: the server's state the draft started from. A refetch (window focus, another observer, a save elsewhere)
// moves both only while the draft has no edits of its own, never over them.
const base = ref<TeamDraft>({ roles: [], defaults: { compact_at_tokens: null } });
const draft = ref<TeamDraft | null>(null);
const dirty = computed(() => draft.value !== null && isDirty(draft.value, base.value));
const restart = (body: Parameters<typeof teamOf>[0]) => {
  base.value = teamOf(body);
  draft.value = teamOf(body);
};
watch(() => roles.data.value, (d) => d && !dirty.value && restart(d), { immediate: true });
const discard = () => (roles.data.value ? restart(roles.data.value) : (draft.value = teamOf(base.value)));
const client = useQueryClient();
// The draft starts again from the PUT's answer (not a later refetch): the server derived the legacy fields from the
// agents, and a draft with stale ones would read as an older client's edit next time (roles.LegacyEdit) and lose the
// agents. Saving also brings the coordinators' and the open threads' leads' models in line: refresh the chat boxes.
const save = useAction(() => roleActions.save(ordered(list()), team().defaults), {
  success: $t("岗位模板已保存"),
  onSuccess: (body) => {
    restart(body);
    client.setQueryData(keys.roles, body);
    void client.invalidateQueries({ queryKey: keys.rolesYaml });
    void client.invalidateQueries(conversationModels);
  },
});
// The server's problems, on their role (its agents' on their rows) by index, the rest on top, until the draft
// changes: a removed, moved or added row or role would put them on another.
const fieldErrors = computed(() => (save.error.value instanceof ApiError ? save.error.value.fields : []));
const errors = computed(() => roleErrors(fieldErrors.value));
const failed = computed(() => new Set(errors.value.roles.keys()));
watch(draft, () => save.error.value && save.reset(), { deep: true });
const layout = useOfficeLayout();
const team = () => draft.value ?? base.value;
const list = () => team().roles;
const problems = computed(() => {
  const own = compactProblem(team().defaults.compact_at_tokens);
  return [...(own ? [$t("团队默认：{p}", { p: own })] : []), ...roleProblems(list())];
});
const canSave = computed(() => dirty.value && problems.value.length === 0 && !save.isPending.value);
const { asking, leave } = useLeaveGuard(dirty);
const warnings = computed(() => roles.data.value?.warnings ?? []);
const windows = computed(() => roles.data.value?.context_windows ?? null);
const changed = computed(() => changedRoles(list(), base.value.roles));
const count = computed(() => changeCount(list(), base.value.roles));

// The open role: ?role=<index> (a phone's back gesture closes it); beside the list on a wide screen.
const route = useRoute();
const router = useRouter();
const returnTo = computed(() => safeSettingsReturn(route.query.from));
const backToSettings = () => returnTo.value && goBackIf(router, returnTo.value, (b) => b.path === returnTo.value);
const pane = usePane();
const wide = computed(() => pane.value.pane === "expanded");
const selected = computed(() => selectedIndex(route.query.role, list().length));
const role = computed(() => (selected.value === null ? null : list()[selected.value]!));
const mode = computed<ListMode>(() => (!wide.value ? "stack" : selected.value === null ? "wide" : "narrow"));
const withRole = (i: number | null) => ({ query: { ...route.query, role: i === null ? undefined : String(i) } });
const open = (i: number) => (wide.value ? router.replace(withRole(i)) : router.push(withRole(i)));
const close = () => (wide.value ? void router.replace(withRole(null)) : goBack(router, withRole(null)));

const setDraft = (roles: RoleView[]) => (draft.value = { ...team(), roles });
const setRole = (i: number, patch: Partial<RoleView>) => setDraft(patchAt(list(), i, patch));
function removeRole(i: number) {
  setDraft(removeAt(list(), i));
  void router.replace(withRole(null));
}
function append(r: RoleView) {
  setDraft([...list(), r]);
  void open(list().length - 1);
}
const addPreset = (p: RoleView) => append(fromPreset(list(), p));
function add() {
  const colors = layout.value.looks.colors;
  append(newRole(list(), colors[list().length % colors.length] ?? "#4C7BD0"));
}
</script>

<template>
  <ScrollPage :title="role && !wide ? roleName(role) : $t('团队岗位')">
  <Loading v-if="!draft" class="flex-1" />
  <main v-else class="at-settings px-4 pb-24 pt-4 sm:px-8 sm:pt-8 single:px-0 single:pb-0 single:pt-0">
    <RoleDetail
      v-if="role && !wide && !yaml"
      phone
      :role="role"
      :roles="draft.roles"
      :layout="layout"
      :defaults="draft.defaults"
      :windows="windows"
      :agent-errors="agentFieldErrors(fieldErrors, selected!)"
      :errors="errors.roles.get(selected!)"
      :dirty="changed.has(selected!)"
      @change="(p) => setRole(selected!, p)" @remove="removeRole(selected!)" @close="close"
    />
    <div v-else class="flex w-full flex-col gap-4 single:px-4 single:pt-2">
      <div v-if="returnTo" class="flex items-center">
        <button
          type="button"
          data-back-project-settings
          class="inline-flex h-8 items-center gap-1.5 rounded-lg px-2.5 text-[13px] font-medium text-muted-foreground transition-colors hover:bg-raised hover:text-foreground"
          @click="backToSettings"
        >
          <ArrowLeft class="size-4" />
          返回项目设置 · 岗位
        </button>
      </div>
      <header class="flex flex-wrap items-end justify-between gap-3">
        <div class="flex flex-col gap-1.5">
          <h1 class="text-2xl font-semibold single:hidden">{{ $t("团队岗位") }}</h1>
          <p class="max-w-[640px] text-[13px] leading-[22px] text-muted-foreground">{{ $t("项目统筹 → 组长 → 岗位（子代理定义）。组长按需从岗位启动子代理，每次一个独立 run，可同时运行多个。") }}</p>
        </div>
        <div class="flex flex-wrap gap-2">
          <ApplyRoleServers :disabled="dirty" />
          <el-button text class="!ml-0 h-[38px]" @click="yaml = !yaml">{{ yaml ? $t("列表视图") : "YAML" }}</el-button>
          <template v-if="!yaml">
            <PresetMenu @pick="addPreset" />
            <el-button type="primary" class="!ml-0 h-[38px]" @click="add"><Plus class="mr-1 size-4" />{{ $t("添加岗位") }}</el-button>
          </template>
        </div>
      </header>
      <Callout v-for="w in warnings" :key="`${w.role}-${w.message}`" tone="warn">{{ w.role ? `${w.role}：` : "" }}{{ serverText(w.text, w.message) }}</Callout>
      <Callout v-if="dirty && problems.length > 0" tone="warn" data-problems>{{ problems.join("；") }}</Callout>
      <Callout v-if="errors.other.length > 0" tone="bad" role="alert" data-save-errors>{{ errors.other.join("；") }}</Callout>
      <YamlEditor v-if="yaml" />
      <template v-else>
        <TeamDefaults v-model="draft.defaults" :narrow="mode !== 'wide'" />
        <div class="flex items-start gap-4">
          <RoleList class="min-w-0 flex-1" :roles="draft.roles" :layout="layout" :mode="mode" :selected="selected" :changed="changed" :failed="failed" :defaults="draft.defaults" :windows="windows" @open="open" />
          <Card v-if="role && wide" as="aside" class="sticky top-4 max-h-[calc(100dvh-2rem)] w-[560px] shrink-0 overflow-y-auto overscroll-contain rounded-xl p-0 shadow-sm">
            <RoleDetail
              :key="selected!"
              :role="role"
              :roles="draft.roles"
              :layout="layout"
              :defaults="draft.defaults"
              :windows="windows"
              :agent-errors="agentFieldErrors(fieldErrors, selected!)"
              :errors="errors.roles.get(selected!)"
              :dirty="changed.has(selected!)"
              @change="(p) => setRole(selected!, p)" @remove="removeRole(selected!)" @close="close"
            />
          </Card>
        </div>
      </template>
    </div>
    <SaveBar v-if="dirty && !yaml" :count="count" :can-save="canSave" :pending="save.isPending.value" @save="save.mutate()" @discard="discard" />
    <ConfirmAction v-model:open="asking" :title="$t('放弃未保存的更改？')" :description="$t('岗位的改动还没有保存，离开这个页面就没了。')" :confirm-label="$t('放弃更改')" @confirm="discard(); leave()" />
  </main>
  </ScrollPage>
</template>
