<script setup lang="ts">
// 新建项目: asks only 3 essential questions upfront — 要做成什么 (goal, also sent as the first message),
// 项目名称, and 代码仓库. All other settings (项目默认交付方式, 项目指令, 工作方式, 统筹与组长模型) are tucked into
//「更多选项」with sensible defaults. Removed 项目团队. Auto-saves a draft across navigations, and redirects to
// `/projects/:pid/overview?plan=splitting` upon creation.
import { $t } from "@/i18n";
import { ChevronDown, ChevronRight } from "lucide-vue-next";
import { computed, onBeforeUnmount, ref, watch } from "vue";
import { useRouter } from "vue-router";
import { projects } from "@/api/actions";
import { useAction } from "@/api/mutations";
import { keys, useNodes, useRoles } from "@/api/queries";
import type { ProjectView } from "@/api/views";
import Card from "@/components/app/Card.vue";
import CardTitle from "@/components/app/CardTitle.vue";
import ChoiceCards from "@/components/app/ChoiceCards.vue";
import AgentPicker from "@/components/app/models/AgentPicker.vue";
import RepoList from "@/components/app/repo/RepoList.vue";
import { reposPayload, type RepoRef } from "@/components/app/repo/repo";
import { WORK_MODES } from "@/components/app/workModes";
import Field from "@/components/common/Field.vue";
import Spinner from "@/components/common/Spinner.vue";
import NavButton from "@/components/shell/NavButton.vue";
import ScrollPage from "@/components/shell/ScrollPage.vue";
import { planOf } from "@/design/plan";
import { MERGE_POLICY_CHOICES, markFirstProjectCreated } from "@/design/settings/state";
import { AUTO_PICK, defaultPick, tierAgents, type AgentPick } from "@/lib/agentPick";
import { MODEL_FORMAT_HINT, validModel } from "@/lib/models";
import { readLocal, writeLocal } from "@/lib/persist";
import { INSTRUCTIONS_MAX } from "@/lib/projectSettings";
import { toast } from "@/lib/toast";
import { cn } from "@/lib/utils";

const DRAFT_KEY = "draft:new-project:v1";

interface NewProjectDraft {
  goal: string;
  name: string;
  repos: RepoRef[];
  mergePolicy: ProjectView["merge_policy"];
  context: string;
  mode: "worktree" | "clone";
  coordinatorPick: AgentPick;
  leadPick: AgentPick;
  moreOpen: boolean;
}

function readNewProjectDraft(): Partial<NewProjectDraft> | null {
  const raw = readLocal(DRAFT_KEY);
  if (!raw) return null;
  try {
    const parsed = JSON.parse(raw) as Partial<NewProjectDraft>;
    return parsed && typeof parsed === "object" ? parsed : null;
  } catch {
    return null;
  }
}

const savedDraft = readNewProjectDraft();

const router = useRouter();
const roles = useRoles();
const nodes = useNodes();

const goal = ref(typeof savedDraft?.goal === "string" ? savedDraft.goal : "");
const name = ref(typeof savedDraft?.name === "string" ? savedDraft.name : "");
const repos = ref<RepoRef[]>(Array.isArray(savedDraft?.repos) ? savedDraft.repos : []);
const mergePolicy = ref<ProjectView["merge_policy"]>(
  savedDraft?.mergePolicy && ["pr", "auto", "manual"].includes(savedDraft.mergePolicy) ? savedDraft.mergePolicy : "pr",
);
const context = ref(typeof savedDraft?.context === "string" ? savedDraft.context : "");
const mode = ref<"worktree" | "clone">(savedDraft?.mode === "clone" ? "clone" : "worktree");
const coordinatorPick = ref<AgentPick>(savedDraft?.coordinatorPick ? { ...AUTO_PICK, ...savedDraft.coordinatorPick } : { ...AUTO_PICK });
const leadPick = ref<AgentPick>(savedDraft?.leadPick ? { ...AUTO_PICK, ...savedDraft.leadPick } : { ...AUTO_PICK });
const moreOpen = ref(Boolean(savedDraft?.moreOpen));

const restoredFromDraft = ref(
  Boolean(savedDraft && (savedDraft.goal?.trim() || savedDraft.name?.trim() || savedDraft.context?.trim() || savedDraft.repos?.length)),
);

function hasDraftContent(): boolean {
  return Boolean(
    goal.value.trim() ||
      name.value.trim() ||
      repos.value.length > 0 ||
      context.value.trim() ||
      mergePolicy.value !== "pr" ||
      mode.value !== "worktree",
  );
}

let cleared = false;
function persistDraft(): void {
  if (cleared) return;
  if (!hasDraftContent()) {
    writeLocal(DRAFT_KEY, null);
    return;
  }
  const payload: NewProjectDraft = {
    goal: goal.value,
    name: name.value,
    repos: repos.value,
    mergePolicy: mergePolicy.value,
    context: context.value,
    mode: mode.value,
    coordinatorPick: coordinatorPick.value,
    leadPick: leadPick.value,
    moreOpen: moreOpen.value,
  };
  writeLocal(DRAFT_KEY, JSON.stringify(payload));
}

function clearDraft(): void {
  goal.value = "";
  name.value = "";
  repos.value = [];
  mergePolicy.value = "pr";
  context.value = "";
  mode.value = "worktree";
  leadPick.value = { ...AUTO_PICK };
  restoredFromDraft.value = false;
  writeLocal(DRAFT_KEY, null);
}

watch([goal, name, repos, mergePolicy, context, mode, coordinatorPick, leadPick, moreOpen], persistDraft, { deep: true });
onBeforeUnmount(persistDraft);

// The coordinator's default once roles and nodes are known (an empty agent is the server's same default).
watch(
  () => [roles.data.value, nodes.isPending.value ? undefined : (nodes.data.value ?? null)] as const,
  ([r, n]) => {
    if (coordinatorPick.value.agent || !r || n === undefined) return;
    coordinatorPick.value = { ...coordinatorPick.value, ...defaultPick(tierAgents(r.roles ?? undefined, "coordinator"), Array.isArray(n) ? n : null) };
  },
  { immediate: true },
);

const defaultSummary = computed(() => {
  const policyText = MERGE_POLICY_CHOICES.find((c) => c.value === mergePolicy.value)?.label ?? "开出 PR 就算完成";
  const modeText = mode.value === "worktree" ? "worktree" : "独立克隆";
  return `都有默认值：${policyText} · ${modeText} · 模型自动分配`;
});

const create = useAction(
  () => {
    const trimmedGoal = goal.value.trim();
    return projects.create({
      name: name.value.trim(),
      description: trimmedGoal || undefined,
      first_message: trimmedGoal || undefined,
      context: context.value,
      work_mode: mode.value,
      merge_policy: mergePolicy.value,
      repos: reposPayload(repos.value),
      coordinator_pick: coordinatorPick.value,
      lead_pick: leadPick.value,
    });
  },
  {
    invalidate: [keys.projects],
    success: (p) => $t("已创建项目「{name}」", { name: p.name }),
    onSuccess: (p) => {
      const trimmedGoal = goal.value.trim();
      const plan = planOf(p.id);
      if (trimmedGoal) plan.goal = trimmedGoal;
      cleared = true;
      writeLocal(DRAFT_KEY, null);
      markFirstProjectCreated();
      void router.push(`/projects/${p.id}/overview?plan=splitting`);
    },
  },
);

const submit = () => {
  if (!name.value.trim()) return;
  if (![coordinatorPick.value, leadPick.value].every((p) => validModel(p.model))) return void toast.error(MODEL_FORMAT_HINT);
  create.mutate();
};

function cancel() {
  persistDraft();
  if (hasDraftContent()) toast.info("已保存草稿，回来时可继续填写");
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
            <p class="text-[13px] leading-[22px] text-muted-foreground">写下要做成什么、起个名字就能开始；统筹会按目标拆里程碑，离开页面会自动保留草稿。</p>
          </div>
        </div>
        <div v-if="restoredFromDraft" class="flex items-center gap-2 rounded-lg bg-raised px-2.5 py-1 text-xs text-muted-foreground">
          <span>已恢复草稿</span>
          <button type="button" class="text-brand hover:underline" @click="clearDraft">清空</button>
        </div>
      </div>

      <Card class="gap-4">
        <Field
          v-slot="{ id }"
          label="要做成什么"
          hint="写清楚想要的结果。统筹会按它拆里程碑并作为第一条消息开工，观察员会按它检查有没有跑偏。"
        >
          <el-input
            :id="id"
            v-model="goal"
            type="textarea"
            :rows="4"
            placeholder="例如：让团队按席位订阅、自动续费、自助开票；到期后保留 7 天宽限期。"
          />
        </Field>

        <Field v-slot="{ id }" :label="$t('项目名称')">
          <el-input :id="id" v-model="name" required placeholder="例如：团队订阅计费" />
        </Field>
      </Card>

      <Card class="gap-3.5">
        <div class="flex flex-col gap-0.5">
          <CardTitle>{{ $t("代码仓库") }}</CardTitle>
          <p class="text-[13px] text-muted-foreground">可以关联一个或多个仓库，也可以先不选，后面到项目设置里再加。</p>
        </div>
        <RepoList v-model="repos" />
      </Card>

      <div class="flex flex-col gap-3">
        <button
          type="button"
          data-new-project-more
          :aria-expanded="moreOpen"
          class="flex w-full items-center gap-2 rounded-xl border border-border bg-panel px-4 py-3 text-left text-[13.5px] transition-colors hover:bg-raised"
          @click="moreOpen = !moreOpen"
        >
          <ChevronDown v-if="moreOpen" class="size-4 shrink-0 text-muted-foreground" />
          <ChevronRight v-else class="size-4 shrink-0 text-muted-foreground" />
          <span class="font-medium">更多选项</span>
          <span class="min-w-0 flex-1 truncate text-xs text-muted-foreground">{{ defaultSummary }}</span>
        </button>

        <div v-if="moreOpen" data-new-project-more-body class="flex flex-col gap-4">
          <Card class="gap-3">
            <div class="flex flex-col gap-0.5">
              <CardTitle>项目默认交付方式</CardTitle>
              <p class="text-[13px] text-muted-foreground">流程图里写了交付方式的按流程图；没选流程或流程图写着“跟随项目默认”时用这里。</p>
            </div>
            <div class="grid gap-2 sm:grid-cols-3" role="radiogroup" aria-label="项目默认交付方式">
              <button
                v-for="m in MERGE_POLICY_CHOICES"
                :key="m.value"
                type="button"
                role="radio"
                :aria-checked="mergePolicy === m.value"
                :data-new-merge-policy="m.value"
                :class="
                  cn(
                    'flex items-start gap-2.5 rounded-xl border p-3 text-left text-[13px] transition-colors',
                    mergePolicy === m.value ? 'border-brand bg-brand/[0.06]' : 'border-border bg-background hover:bg-raised',
                  )
                "
                @click="mergePolicy = m.value"
              >
                <span
                  :class="
                    cn(
                      'mt-0.5 flex size-4 shrink-0 items-center justify-center rounded-full border',
                      mergePolicy === m.value ? 'border-brand bg-brand' : 'border-muted-foreground/50',
                    )
                  "
                >
                  <span v-if="mergePolicy === m.value" class="size-1.5 rounded-full bg-white" />
                </span>
                <span class="flex min-w-0 flex-1 flex-col gap-0.5">
                  <span class="font-medium leading-5">{{ m.label }}</span>
                  <span class="text-xs leading-4 text-muted-foreground">{{ m.hint }}</span>
                </span>
              </button>
            </div>
          </Card>

          <Card class="gap-3">
            <Field
              v-slot="{ id }"
              :label="$t('项目指令')"
              hint="类似 CLAUDE.md：技术约定、怎么跑测试、不能动的地方。每个新会话都会读取，之后可在“项目设置 → 目标和名称”里修改。"
            >
              <el-input
                :id="id"
                v-model="context"
                type="textarea"
                :rows="3"
                :maxlength="INSTRUCTIONS_MAX"
                :placeholder="$t('技术栈、约定、怎么跑测试、不能动的地方、仓库 org/web 的基准分支：develop……')"
              />
            </Field>
          </Card>

          <Card class="gap-3.5">
            <CardTitle>{{ $t("工作方式") }}</CardTitle>
            <ChoiceCards v-model="mode" :label="$t('工作方式')" :options="WORK_MODES" />
          </Card>

          <Card class="gap-3" data-testid="new-project-models">
            <CardTitle>{{ $t("模型") }}</CardTitle>
            <p class="text-[13px] text-muted-foreground">{{ $t("统筹和讨论串组长各用岗位里的哪个方案；只列出有可用节点的方案。模型留空用方案默认，也可以直接输入模型 ID；之后可在项目设置或输入框下方切换。") }}</p>
            <Field :label="$t('统筹')">
              <AgentPicker v-model="coordinatorPick" tier="coordinator" :label="$t('统筹方案')" effort live />
            </Field>
            <Field label="组长" :hint="$t('自动：在岗位启用的方案间按负载分配。')">
              <AgentPicker v-model="leadPick" tier="lead" :label="$t('讨论串组长方案')" :auto="$t('自动（按负载分配）')" effort live />
            </Field>
          </Card>
        </div>
      </div>

      <div class="flex justify-end gap-2 pt-1">
        <el-button size="large" @click="cancel">{{ $t("取消") }}</el-button>
        <el-button type="primary" size="large" native-type="submit" :disabled="!name.trim() || create.isPending.value">
          <Spinner v-if="create.isPending.value" /> 创建并开始
        </el-button>
      </div>
    </form>
  </main>
  </ScrollPage>
</template>
