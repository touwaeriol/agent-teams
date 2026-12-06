<script setup lang="ts">
// 技能与 MCP: the user's library. Skills are uploaded folders (read-only here; uploading a name
// again replaces it), MCP servers are .mcp.json entries. Roles tick what their employees bring in
// 团队岗位; this page never shows who uses what.
import { $t } from "@/i18n";
import { Plus, Search } from "lucide-vue-next";
import { computed, ref } from "vue";
import { mcpServers as mcpActions, skills as skillActions } from "@/api/actions";
import { useAction } from "@/api/mutations";
import { keys, useMcpServers, useSkills } from "@/api/queries";
import type { McpServerView, SkillFile, SkillView } from "@/api/views";
import FolderButton from "@/components/app/library/FolderButton.vue";
import ConfirmAction from "@/components/common/ConfirmAction.vue";
import Loading from "@/components/common/Loading.vue";
import ScrollPage from "@/components/shell/ScrollPage.vue";
import { cn } from "@/lib/utils";
import IconPicker from "./capabilities/IconPicker.vue";
import ItemRow, { type RowCommand } from "./capabilities/ItemRow.vue";
import McpDialog from "./capabilities/McpDialog.vue";
import SkillDrawer from "./capabilities/SkillDrawer.vue";
import { draftOf, groups, mcpItem, skillItem, type Item, type Tab } from "./capabilities/caps";

const skillList = useSkills();
const mcpList = useMcpServers();
const items = computed(() => [...(skillList.data.value?.skills ?? []).map(skillItem), ...(mcpList.data.value?.servers ?? []).map(mcpItem)]);
const tab = ref<Tab>("all");
const query = ref("");
const shown = computed(() => groups(items.value, tab.value, query.value));
const TABS: { value: Tab; label: string }[] = [
  { value: "all", label: $t("全部") },
  { value: "skill", label: $t("技能") },
  { value: "mcp", label: $t("MCP 服务器") },
];

const viewing = ref<string | null>(null);
const skill = computed<SkillView | null>(() => skillList.data.value?.skills?.find((s) => s.name === viewing.value) ?? null);
const editing = ref<McpServerView | null>(null);
const dialog = ref(false);
const removing = ref<Item | null>(null);
const iconFor = ref<Item | null>(null);
const picker = ref<InstanceType<typeof IconPicker> | null>(null);

const skillKeys = [keys.skills, keys.roles];
const upload = useAction((files: SkillFile[]) => skillActions.create({ files }), {
  invalidate: skillKeys,
  success: $t("技能已上传"),
  onSuccess: (s) => s.name === viewing.value && skillList.refetch(),
});
const setIcon = useAction(({ item, icon }: { item: Item; icon: string }) => saveIcon(item, icon), { invalidate: [keys.skills, keys.mcpServers], success: $t("图标已更新") });
const remove = useAction((item: Item) => (item.kind === "mcp" ? mcpActions.remove(item.server!.id) : skillActions.remove(item.skill!.id)), {
  invalidate: [...skillKeys, keys.mcpServers],
  success: $t("已删除"),
  onSuccess: () => (viewing.value = null),
});

function saveIcon(item: Item, icon: string) {
  if (item.kind === "skill") return skillActions.setIcon(item.skill!.id, icon);
  return mcpActions.update(item.server!.id, draftOf(item.server!, { icon }));
}

const ACTIONS: Record<RowCommand, (item: Item) => void> = {
  open: (item) => (item.kind === "mcp" ? openMcp(item.server!) : (viewing.value = item.name)),
  icon: (item) => {
    iconFor.value = item;
    picker.value?.open();
  },
  remove: (item) => (removing.value = item),
};

function openMcp(m: McpServerView | null) {
  editing.value = m;
  dialog.value = true;
}
</script>

<template>
  <ScrollPage :title="$t('技能与 MCP')">
  <main class="at-settings px-4 pb-14 pt-4 sm:px-8 sm:pt-9">
    <div class="flex w-full flex-col gap-6">
      <header class="flex flex-wrap items-end gap-3">
        <div class="flex min-w-0 flex-1 basis-72 flex-col gap-1">
          <h1 class="text-2xl font-semibold single:hidden">{{ $t("技能与 MCP") }}</h1>
          <p class="text-[13px] text-muted-foreground">{{ $t("你的技能和 MCP 服务器。到 团队岗位 里勾上，岗位的员工开会话时就会带上。") }}</p>
        </div>
        <div class="flex flex-wrap gap-2">
          <el-button @click="openMcp(null)"><Plus class="size-4" />{{ $t("添加 MCP 服务器") }}</el-button>
          <FolderButton primary :pending="upload.isPending.value" :label="$t('上传技能文件夹')" @files="(f: SkillFile[]) => upload.mutate(f)" />
        </div>
      </header>

      <div class="flex flex-wrap items-center gap-2.5">
        <label class="flex h-9 min-w-0 flex-1 basis-64 items-center gap-2 rounded-[10px] bg-raised px-3 text-[13px] text-muted-foreground">
          <Search class="size-4 shrink-0" />
          <input v-model="query" :placeholder="$t('筛选技能和 MCP')" :aria-label="$t('筛选技能和 MCP')" class="min-w-0 flex-1 bg-transparent text-foreground outline-none" />
        </label>
        <div role="tablist" class="inline-flex gap-0.5 rounded-[10px] bg-raised p-[3px]">
          <button
            v-for="t in TABS"
            :key="t.value"
            type="button"
            role="tab"
            :aria-selected="tab === t.value"
            :class="cn('rounded-[7px] px-3 py-1 text-[13px]', tab === t.value ? 'bg-panel font-medium shadow-sm' : 'text-muted-foreground')"
            @click="tab = t.value"
          >
            {{ t.label }}
          </button>
        </div>
      </div>

      <Loading v-if="skillList.isLoading.value || mcpList.isLoading.value" />
      <p v-else-if="mcpList.data.value && !mcpList.data.value.ready" class="text-[13px] text-amber-700 dark:text-amber-300">
        {{ $t("服务没有配置 AGENT_TEAMS_SECRET_KEYS，带环境变量或请求头的 MCP 服务器暂时不能保存。") }}
      </p>
      <section v-for="g in shown" :key="g.title" class="flex flex-col">
        <h2 class="pb-1.5 text-xs font-semibold text-muted-foreground">
          {{ g.title }} <span class="font-normal">{{ g.items.length }}</span>
        </h2>
        <ItemRow v-for="i in g.items" :key="i.key" :item="i" @command="(c: RowCommand) => ACTIONS[c](i)" />
      </section>
      <p v-if="!shown.length && !skillList.isLoading.value" class="py-10 text-center text-[13px] text-muted-foreground">{{ $t("没有符合的技能或 MCP 服务器") }}</p>
      <p class="text-xs text-muted-foreground">{{ $t("技能是一个带 SKILL.md 的文件夹，在本地写好后上传；要改就改好再重新上传，同名覆盖。MCP 服务器直接在这里写配置，点开就能编辑。") }}</p>
    </div>

    <IconPicker ref="picker" class="hidden" :has-icon="false" @pick="(icon: string) => iconFor && setIcon.mutate({ item: iconFor, icon })" />
    <SkillDrawer
      :skill="skill"
      :uploading="upload.isPending.value"
      @close="viewing = null"
      @upload="(f: SkillFile[]) => upload.mutate(f)"
      @icon="(icon: string) => skill && setIcon.mutate({ item: skillItem(skill), icon })"
      @remove="skill && (removing = skillItem(skill))"
    />
    <McpDialog v-model:open="dialog" :server="editing" />
    <ConfirmAction
      :open="!!removing"
      :title="$t('删除 {name}？', { name: removing?.name ?? '' })"
      :description="$t('带上它的岗位会去掉它，已经开工的员工下次开会话时生效。')"
      @update:open="(v: boolean) => !v && (removing = null)"
      @confirm="removing && remove.mutate(removing)"
    />
  </main>
  </ScrollPage>
</template>
