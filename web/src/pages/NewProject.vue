<script setup lang="ts">
// 新建项目: name, 项目指令 (context), repositories, work mode, the per-thread team from the role templates,
// the agent picks (#151: the coordinator's, by default its role's first enabled agent a node can run; new threads'
// lead, by default automatic) and an optional first message for the coordinator.
import { $t } from "@/i18n";
import { computed, ref, watch } from "vue";
import { RouterLink, useRouter } from "vue-router";
import { projects } from "@/api/actions";
import { useAction } from "@/api/mutations";
import { keys, useNodes, useRoles } from "@/api/queries";
import Card from "@/components/app/Card.vue";
import CardTitle from "@/components/app/CardTitle.vue";
import ChoiceCards from "@/components/app/ChoiceCards.vue";
import RepoList from "@/components/app/repo/RepoList.vue";
import { reposPayload, type RepoRef } from "@/components/app/repo/repo";
import { teamChips } from "@/components/app/roles";
import { WORK_MODES } from "@/components/app/workModes";
import AgentPicker from "@/components/app/models/AgentPicker.vue";
import Field from "@/components/common/Field.vue";
import Spinner from "@/components/common/Spinner.vue";
import { AUTO_PICK, defaultPick, tierAgents } from "@/lib/agentPick";
import { MODEL_FORMAT_HINT, validModel } from "@/lib/models";
import { INSTRUCTIONS_MAX } from "@/lib/projectSettings";
import { toast } from "@/lib/toast";
import NavButton from "@/components/shell/NavButton.vue";
import ScrollPage from "@/components/shell/ScrollPage.vue";

const router = useRouter();
const roles = useRoles();
const nodes = useNodes();
const name = ref("");
const context = ref("");
const repos = ref<RepoRef[]>([]);
const mode = ref<"worktree" | "clone">("worktree");
const first = ref("");
const coordinatorPick = ref({ ...AUTO_PICK });
const leadPick = ref({ ...AUTO_PICK });
// The coordinator's default once roles and nodes are known (an empty agent is the server's same default).
watch(
  () => [roles.data.value, nodes.isPending.value ? undefined : (nodes.data.value ?? null)] as const,
  ([r, n]) => {
    if (coordinatorPick.value.agent || !r || n === undefined) return;
    coordinatorPick.value = { ...coordinatorPick.value, ...defaultPick(tierAgents(r.roles ?? undefined, "coordinator"), Array.isArray(n) ? n : null) };
  },
  { immediate: true },
);
const create = useAction(
  () =>
    projects.create({
      name: name.value.trim(),
      context: context.value,
      work_mode: mode.value,
      first_message: first.value.trim() || undefined,
      repos: reposPayload(repos.value),
      coordinator_pick: coordinatorPick.value,
      lead_pick: leadPick.value,
    }),
  { invalidate: [keys.projects], success: (p) => $t("已创建项目「{name}」", { name: p.name }), onSuccess: (p) => void router.push(`/projects/${p.id}`) },
);
const submit = () => {
  if (!name.value.trim()) return;
  // The model boxes update the picks as you type (live): a wrong format is refused here, not sent.
  if (![coordinatorPick.value, leadPick.value].every((p) => validModel(p.model))) return void toast.error(MODEL_FORMAT_HINT);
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
        <CardTitle>{{ $t("模型") }}</CardTitle>
        <p class="text-[13px] text-muted-foreground">{{ $t("统筹和讨论串组长各用岗位里的哪个方案；只列出有可用节点的方案。模型留空用方案默认，也可以直接输入模型 ID；之后可在项目设置或输入框下方切换。") }}</p>
        <Field :label="$t('统筹')">
          <AgentPicker v-model="coordinatorPick" tier="coordinator" :label="$t('统筹方案')" effort live />
        </Field>
        <Field :label="$t('讨论串组长')" :hint="$t('自动：在岗位启用的方案间按负载分配。')">
          <AgentPicker v-model="leadPick" tier="lead" :label="$t('讨论串组长方案')" :auto="$t('自动（按负载分配）')" effort live />
        </Field>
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
