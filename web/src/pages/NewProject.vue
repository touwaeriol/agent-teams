<script setup lang="ts">
// 新建项目: name, 项目指令 (context), repositories, work mode, the per-thread team from the role templates,
// the project's models (跟随岗位配置 unless set: the coordinator, the threads per type), the coordinator's 启动方案 (#143: a role agent,
// sent as coordinator_agent; its model is the 统筹 field, coordinator_model) and an optional first message for the coordinator.
import { $t } from "@/i18n";
import { computed, ref } from "vue";
import { RouterLink, useRouter } from "vue-router";
import { projects } from "@/api/actions";
import { useAction } from "@/api/mutations";
import { keys, useRoles } from "@/api/queries";
import Card from "@/components/app/Card.vue";
import CardTitle from "@/components/app/CardTitle.vue";
import ChoiceCards from "@/components/app/ChoiceCards.vue";
import RepoList from "@/components/app/repo/RepoList.vue";
import { reposPayload, type RepoRef } from "@/components/app/repo/repo";
import { teamChips } from "@/components/app/roles";
import { WORK_MODES } from "@/components/app/workModes";
import ModelPicker from "@/components/app/models/ModelPicker.vue";
import StartAgentPicker from "@/components/app/models/StartAgentPicker.vue";
import Field from "@/components/common/Field.vue";
import Spinner from "@/components/common/Spinner.vue";
import { MODEL_FORMAT_HINT, offersCodex, projectModelStatus, validModel, type ProjectField, type Runtime } from "@/lib/models";
import { INSTRUCTIONS_MAX } from "@/lib/projectSettings";
import { toast } from "@/lib/toast";
import NavButton from "@/components/shell/NavButton.vue";
import ScrollPage from "@/components/shell/ScrollPage.vue";

const router = useRouter();
const roles = useRoles();
const name = ref("");
const context = ref("");
const repos = ref<RepoRef[]>([]);
const mode = ref<"worktree" | "clone">("worktree");
const first = ref("");
/** The project's models; "" = 跟随岗位配置. */
const NONE = { coordinator_model: "", thread_model: "", thread_codex_model: "" };
const picked = ref({ ...NONE });
const pickModels = ref(false);
/** 统筹启动方案: a coordinator role agent ("" = automatic). */
const coordinatorAgent = ref("");
const MODEL_FIELDS: { key: keyof typeof NONE; runtime: Runtime; field: ProjectField; label: string }[] = [
  { key: "coordinator_model", runtime: "claude", field: "coordinator", label: $t("统筹") },
  { key: "thread_model", runtime: "claude", field: "claude", label: $t("讨论串 · Claude Code") },
  { key: "thread_codex_model", runtime: "codex", field: "codex", label: $t("讨论串 · Codex") },
];
const roleList = computed(() => roles.data.value?.roles ?? []);
const coordinatorRuntime = computed(() => (roleList.value.find((r) => r.tier === "coordinator")?.agents?.find((a) => a.id === coordinatorAgent.value)?.runtime ?? "claude") as Runtime);
const modelFields = computed(() =>
  MODEL_FIELDS.filter((f) => f.runtime !== "codex" || offersCodex(roleList.value, picked.value.thread_codex_model)).map((f) => (f.field === "coordinator" ? { ...f, runtime: coordinatorRuntime.value } : f)),
);
const statusOf = (f: (typeof MODEL_FIELDS)[number]) => projectModelStatus(picked.value[f.key], roleList.value, f.field);
function followRoles() {
  picked.value = { ...NONE };
  coordinatorAgent.value = "";
  pickModels.value = false;
}
const create = useAction(
  () =>
    projects.create({
      name: name.value.trim(),
      context: context.value,
      work_mode: mode.value,
      first_message: first.value.trim() || undefined,
      repos: reposPayload(repos.value),
      ...picked.value,
      ...(coordinatorAgent.value ? { coordinator_agent: coordinatorAgent.value } : {}),
    }),
  { invalidate: [keys.projects], success: (p) => $t("已创建项目「{name}」", { name: p.name }), onSuccess: (p) => void router.push(`/projects/${p.id}`) },
);
const submit = () => {
  if (!name.value.trim()) return;
  // The model boxes update `picked` as you type (live): a wrong format is refused here, not sent.
  if (!Object.values(picked.value).every(validModel)) return void toast.error(MODEL_FORMAT_HINT);
  create.mutate();
};
const chips = computed(() => teamChips(roles.data.value?.roles ?? []));
</script>

<template>
  <ScrollPage :title="$t('新建项目')">
  <main class="px-4 pb-14 pt-4 sm:px-8 sm:pt-10">
    <form class="mx-auto flex max-w-[760px] flex-col gap-6" @submit.prevent="submit">
      <div class="flex items-start gap-1">
        <NavButton class="single:hidden" />
        <div class="flex flex-col gap-1.5">
          <h1 class="text-2xl font-semibold single:hidden">{{ $t("新建项目") }}</h1>
          <p class="text-[13px] leading-[22px] text-muted-foreground">{{ $t("项目是入口：你和项目统筹聊需求，统筹开讨论串，组长带成员在仓库里完成。") }}</p>
        </div>
      </div>
      <Card class="gap-4">
        <Field v-slot="{ id }" :label="$t('项目名称')">
          <el-input :id="id" v-model="name" required :placeholder="$t('例如：agent team')" />
        </Field>
        <Field v-slot="{ id }" :label="$t('项目指令')" :hint="$t('类似 CLAUDE.md：统筹、组长和每个成员的每个新会话都会读取并遵循；各仓库的基准分支也写在这里。之后在 设置 → 记忆 里修改。')">
          <el-input :id="id" v-model="context" type="textarea" :rows="4" :maxlength="INSTRUCTIONS_MAX" :placeholder="$t('技术栈、约定、怎么跑测试、不能动的地方、仓库 org/web 的基准分支：develop……')" />
        </Field>
      </Card>
      <Card class="gap-4">
        <CardTitle>{{ $t("代码仓库") }}</CardTitle>
        <RepoList v-model="repos" />
      </Card>
      <Card class="gap-3.5">
        <CardTitle>{{ $t("工作方式") }}</CardTitle>
        <ChoiceCards v-model="mode" :label="$t('工作方式')" :options="WORK_MODES" />
      </Card>
      <Card class="gap-3">
        <CardTitle>
          {{ $t("项目团队") }}
          <template #action><RouterLink to="/settings/team" class="text-[13px] underline-offset-2 hover:underline">{{ $t("编辑岗位模板") }}</RouterLink></template>
        </CardTitle>
        <p class="text-[13px] text-muted-foreground">{{ $t("每个讨论串配一个组长，组长按需从下面的岗位定义启动子代理。") }}</p>
        <div class="flex flex-wrap gap-2">
          <span v-for="r in chips" :key="r.name" class="flex h-[34px] items-center gap-2 rounded-lg border bg-background px-3 text-[13px]">
            {{ r.name }}
            <span class="text-[11px] text-muted-foreground">{{ r.kind }}</span>
          </span>
        </div>
      </Card>
      <Card class="gap-3" data-testid="new-project-models">
        <CardTitle>
          {{ $t("模型") }}
          <template #action>
            <button v-if="pickModels" type="button" class="text-[13px] underline-offset-2 hover:underline" @click="followRoles">{{ $t("全部跟随岗位配置") }}</button>
            <button v-else type="button" class="text-[13px] underline-offset-2 hover:underline" @click="pickModels = true">{{ $t("按类型指定") }}</button>
          </template>
        </CardTitle>
        <p class="text-[13px] text-muted-foreground">{{ $t("默认跟随岗位配置（每个岗位用自己的模型）；指定后覆盖这个项目里统筹、或同类型的组长和成员的模型，可以直接输入模型 ID；之后可在项目设置里修改。") }}</p>
        <Field :label="$t('统筹启动方案')" :hint="$t('只决定统筹的第一个会话用哪个方案，之后还能在统筹对话里切换；模型用「按类型指定」里的统筹，没指定就用方案默认。')">
          <StartAgentPicker v-model:agent="coordinatorAgent" tier="coordinator" :label="$t('统筹启动方案')" agent-only />
        </Field>
        <div v-if="pickModels" class="grid gap-3 sm:grid-cols-[repeat(auto-fit,minmax(200px,1fr))]">
          <Field v-for="f in modelFields" :key="f.key" v-slot="{ id }" :label="f.label" :hint="statusOf(f)">
            <ModelPicker :id="id" v-model="picked[f.key]" live :runtime="f.runtime" :label="f.label" :placeholder="$t('跟随岗位配置')" class="at-select-36" />
          </Field>
        </div>
      </Card>
      <Field v-slot="{ id }" :label="$t('第一件事（可选，直接发给项目统筹）')">
        <el-input :id="id" v-model="first" type="textarea" :rows="3" :placeholder="$t('例如：给项目加上置顶、归档、删除')" class="at-input-white" />
      </Field>
      <div class="flex justify-end gap-2">
        <el-button size="large" @click="router.push('/projects')">{{ $t("取消") }}</el-button>
        <el-button type="primary" size="large" native-type="submit" :disabled="!name.trim() || create.isPending.value">
          <Spinner v-if="create.isPending.value" /> {{ $t("创建项目") }}
        </el-button>
      </div>
    </form>
  </main>
  </ScrollPage>
</template>
