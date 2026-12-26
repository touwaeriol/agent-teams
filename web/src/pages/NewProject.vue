<script setup lang="ts">
// 新建项目: what it is to become (the goal, also the coordinator's first message), a name and the repositories; the rest
// has defaults under 更多选项 (delivery, 项目指令, work mode, the agent picks of #151). What is typed is kept as a draft of this
// user until the project is created.
import { ChevronDown, ChevronRight } from "lucide-vue-next";
import { computed, ref, watch } from "vue";
import { useRouter } from "vue-router";
import { projects } from "@/api/actions";
import { useAction } from "@/api/mutations";
import { keys, useMe, useNodes, useProjects, useRoles } from "@/api/queries";
import Card from "@/components/app/Card.vue";
import CardTitle from "@/components/app/CardTitle.vue";
import ChoiceCards from "@/components/app/ChoiceCards.vue";
import AgentPicker from "@/components/app/models/AgentPicker.vue";
import RepoList from "@/components/app/repo/RepoList.vue";
import { WORK_MODES } from "@/components/app/workModes";
import Field from "@/components/common/Field.vue";
import RadioCards from "@/components/common/RadioCards.vue";
import Spinner from "@/components/common/Spinner.vue";
import NavButton from "@/components/shell/NavButton.vue";
import ScrollPage from "@/components/shell/ScrollPage.vue";
import { $t } from "@/i18n";
import { defaultPick, tierAgents } from "@/lib/agentPick";
import { MERGE_POLICIES, deliveryLabel } from "@/lib/delivery";
import { MODEL_FORMAT_HINT, validModel } from "@/lib/models";
import { draftText, emptyForm, formOf, hasContent, projectInput } from "@/lib/newProject";
import { draftKey, useDraft } from "@/lib/persist";
import { GOAL_MAX, INSTRUCTIONS_MAX } from "@/lib/projectSettings";
import { askForPush } from "@/lib/pushPrompt";
import { toast } from "@/lib/toast";

const router = useRouter();
const me = useMe();
const roles = useRoles();
const nodes = useNodes();
const all = useProjects();
const form = ref(emptyForm());
const more = ref(false);

const key = computed(() => draftKey(me.data.value?.id, "new-project", "form"));
const draft = useDraft(key);
const restored = ref(false);
watch(
  key,
  (k) => {
    const kept = k ? formOf(draft.value) : null;
    if (!kept) return;
    form.value = kept;
    restored.value = true;
  },
  { immediate: true },
);
watch(form, (f) => (draft.value = draftText(f)), { deep: true });
function clear() {
  form.value = { ...emptyForm(), coordinator_pick: form.value.coordinator_pick };
  restored.value = false;
}

// The coordinator's default once roles and nodes are known (an empty agent is the server's same default).
watch(
  () => [roles.data.value, nodes.isPending.value ? undefined : (nodes.data.value ?? null)] as const,
  ([r, n]) => {
    if (form.value.coordinator_pick.agent || !r || n === undefined) return;
    form.value.coordinator_pick = { ...form.value.coordinator_pick, ...defaultPick(tierAgents(r.roles ?? undefined, "coordinator"), Array.isArray(n) ? n : null) };
  },
  { immediate: true },
);

const summary = computed(() =>
  [deliveryLabel(form.value.merge_policy), WORK_MODES.find((m) => m.id === form.value.work_mode)?.title, form.value.lead_pick.agent ? "" : $t("组长模型自动")].filter(Boolean).join(" · "),
);

/** The user has no project yet (sessions do not count); unknown while the list has not loaded. */
const first = computed(() => all.data.value !== undefined && !all.data.value.some((p) => p.kind === "project"));
const create = useAction((isFirst: boolean) => projects.create(projectInput(form.value)).then((p) => ({ ...p, isFirst })), {
  invalidate: [keys.projects],
  success: (p) => $t("已创建项目「{name}」", { name: p.name }),
  onSuccess: (p) => {
    form.value = emptyForm();
    if (p.isFirst && me.data.value) askForPush(me.data.value.id);
    void router.push(`/projects/${p.id}/overview`);
  },
});
const submit = () => {
  if (!form.value.name.trim()) return;
  // The model boxes update the picks as you type (live): a wrong format is refused here, not sent.
  if (![form.value.coordinator_pick, form.value.lead_pick].every((p) => validModel(p.model))) return void toast.error(MODEL_FORMAT_HINT);
  create.mutate(first.value);
};
function cancel() {
  if (hasContent(form.value)) toast.info($t("已保存草稿，回来可以接着填"));
  void router.push("/projects");
}
</script>

<template>
  <ScrollPage :title="$t('新建项目')">
  <main class="px-4 pb-14 pt-4 sm:px-8 sm:pt-10">
    <form class="mx-auto flex max-w-[720px] flex-col gap-5" @submit.prevent="submit">
      <div class="flex flex-wrap items-start justify-between gap-2">
        <div class="flex items-start gap-1">
          <NavButton class="single:hidden" />
          <div class="flex flex-col gap-1.5">
            <h1 class="text-2xl font-semibold single:hidden">{{ $t("新建项目") }}</h1>
            <p class="text-[13px] leading-[22px] text-muted-foreground">{{ $t("写下要做成什么、起个名字就能开始；统筹会按目标拆里程碑。离开这个页面会保留草稿。") }}</p>
          </div>
        </div>
        <div v-if="restored" class="flex items-center gap-2 rounded-lg bg-raised px-2.5 py-1 text-xs text-muted-foreground" data-draft-restored>
          {{ $t("已恢复草稿") }}
          <button type="button" class="text-brand hover:underline" @click="clear">{{ $t("清空") }}</button>
        </div>
      </div>

      <Card class="gap-4">
        <Field v-slot="{ id }" :label="$t('要做成什么')" :hint="$t('写清楚想要的结果。统筹会按它拆里程碑，观察员会按它检查有没有跑偏；之后在“项目设置 → 目标和名称”里改。')">
          <el-input :id="id" v-model="form.goal" type="textarea" :rows="4" :maxlength="GOAL_MAX" data-new-goal :placeholder="$t('例如：让团队按席位订阅、自动续费、自助开票；到期后保留 7 天宽限期。')" />
        </Field>
        <Field v-slot="{ id }" :label="$t('项目名称')">
          <el-input :id="id" v-model="form.name" required maxlength="200" data-new-name :placeholder="$t('例如：团队订阅计费')" />
        </Field>
      </Card>

      <Card class="gap-3.5">
        <div class="flex flex-col gap-0.5">
          <CardTitle>{{ $t("代码仓库") }}</CardTitle>
          <p class="text-[13px] text-muted-foreground">{{ $t("可以关联一个或多个仓库，也可以先不选，之后到项目设置里再加。") }}</p>
        </div>
        <RepoList v-model="form.repos" />
      </Card>

      <button type="button" data-new-more :aria-expanded="more" class="flex w-full items-center gap-2 rounded-xl border bg-panel px-4 py-3 text-left text-[13.5px] transition-colors hover:bg-raised" @click="more = !more">
        <component :is="more ? ChevronDown : ChevronRight" class="size-4 shrink-0 text-muted-foreground" />
        <span class="shrink-0 font-medium">{{ $t("更多选项") }}</span>
        <span class="min-w-0 flex-1 truncate text-xs text-muted-foreground">{{ summary }}</span>
      </button>
      <template v-if="more">
        <Card class="gap-3">
          <div class="flex flex-col gap-0.5">
            <CardTitle>{{ $t("项目默认的交付方式") }}</CardTitle>
            <p class="text-[13px] text-muted-foreground">{{ $t("流程图最后一步写了怎么交付的，按流程图；没选流程或写着“跟随项目默认”时，用这里的。") }}</p>
          </div>
          <RadioCards class="grid-cols-[repeat(auto-fit,minmax(180px,1fr))]" :options="MERGE_POLICIES" :value="form.merge_policy" :label="$t('项目默认的交付方式')" @change="(v) => (form.merge_policy = v)" />
        </Card>
        <Card>
          <Field v-slot="{ id }" :label="$t('项目指令')" :hint="$t('类似 CLAUDE.md：统筹、组长和每个成员的每个新会话都会读取并遵循；各仓库的基准分支也写在这里。之后在“项目设置 → 目标和名称”里修改。')">
            <el-input :id="id" v-model="form.context" type="textarea" :rows="4" :maxlength="INSTRUCTIONS_MAX" :placeholder="$t('技术栈、约定、怎么跑测试、不能动的地方、仓库 org/web 的基准分支：develop……')" />
          </Field>
        </Card>
        <Card class="gap-3.5">
          <CardTitle>{{ $t("工作方式") }}</CardTitle>
          <ChoiceCards v-model="form.work_mode" :label="$t('工作方式')" :options="WORK_MODES" />
        </Card>
        <Card class="gap-3" data-testid="new-project-models">
          <CardTitle>{{ $t("模型") }}</CardTitle>
          <p class="text-[13px] text-muted-foreground">{{ $t("统筹和任务组长各用岗位里的哪个方案；只列出有可用节点的方案。模型留空用方案默认，也可以直接输入模型 ID；之后可在项目设置或输入框下方切换。") }}</p>
          <Field :label="$t('统筹')">
            <AgentPicker v-model="form.coordinator_pick" tier="coordinator" :label="$t('统筹方案')" effort live />
          </Field>
          <Field :label="$t('任务组长')" :hint="$t('自动：在岗位启用的方案间按负载分配。')">
            <AgentPicker v-model="form.lead_pick" tier="lead" :label="$t('任务组长方案')" :auto="$t('自动（按负载分配）')" effort live />
          </Field>
        </Card>
      </template>

      <div class="flex justify-end gap-2">
        <el-button size="large" @click="cancel">{{ $t("取消") }}</el-button>
        <el-button type="primary" size="large" native-type="submit" :disabled="!form.name.trim() || create.isPending.value">
          <Spinner v-if="create.isPending.value" /> {{ $t("创建并开始") }}
        </el-button>
      </div>
    </form>
  </main>
  </ScrollPage>
</template>
