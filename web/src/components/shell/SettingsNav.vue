<script setup lang="ts">
// Settings sidebar (SettingsNav board): back to the last project (lastProject.ts), the settings pages, then 管理 (the /admin/* pages) for admins only.
// Each page is one line (icon + title); its hint is the hover tooltip (title).
import { $t } from "@/i18n";
import {
  ArrowLeft,
  Brain,
  CalendarClock,
  Cpu,
  FolderSync,
  GitBranch,
  Github,
  Library,
  MessageSquareText,
  Palette,
  Puzzle,
  ScrollText,
  Server,
  SlidersHorizontal,
  UserCog,
  Users,
  Workflow,
} from "lucide-vue-next";
import { computed, onMounted, ref } from "vue";
import { RouterLink } from "vue-router";
import type { UserView } from "@/api/views";
import Initial from "@/components/app/Initial.vue";
import Logo from "@/components/common/Logo.vue";
import { cn } from "@/lib/utils";
import { boardLink } from "./lastBoard";
import { backTarget, lastProject } from "./lastProject";

const props = defineProps<{ me: UserView }>();
const emit = defineEmits<{ navigate: [] }>();
const SETTINGS = [
  {
    to: "/settings/team",
    icon: Users,
    label: $t("团队岗位"),
    hint: $t("统筹、组长和成员模板"),
  },
  {
    to: "/settings/capabilities",
    icon: Puzzle,
    label: $t("技能与 MCP"),
    hint: $t("员工带上的技能和 MCP"),
  },
  {
    to: "/settings/workflows",
    icon: Workflow,
    label: $t("工作流程"),
    hint: $t("流程图：一件事分几步、怎么做"),
  },
  {
    to: "/settings/nodes",
    icon: Cpu,
    label: $t("节点"),
    hint: $t("运行成员的机器"),
  },
  {
    to: "/settings/git",
    icon: GitBranch,
    label: $t("Git 仓库"),
    hint: $t("GitHub 连接和其他 Git 仓库"),
  },
  {
    to: "/settings/servers",
    icon: Server,
    label: $t("服务器"),
    hint: $t("员工能访问的远程机器"),
  },
  {
    to: "/settings/storage",
    icon: FolderSync,
    label: $t("共享文件夹"),
    hint: $t("挂到每个节点上的持久目录"),
  },
  {
    to: "/settings/memory",
    icon: Brain,
    label: $t("我的记忆"),
    hint: $t("所有项目共用的偏好"),
  },
  {
    to: "/settings/appearance",
    icon: Palette,
    label: $t("外观与语言"),
    hint: $t("主题和界面语言"),
  },
];
const ADMIN = [
  {
    to: "/admin/users",
    icon: UserCog,
    label: $t("用户"),
    hint: $t("账号、角色和节点"),
  },
  {
    to: "/admin/platform",
    icon: SlidersHorizontal,
    label: $t("平台设置"),
    hint: $t("注册、限额和语音输入"),
  },
  {
    to: "/admin/library",
    icon: Library,
    label: $t("内置命令和技能"),
    hint: $t("内置命令、技能"),
  },
  {
    to: "/admin/feedback",
    icon: MessageSquareText,
    label: $t("反馈"),
    hint: $t("用户提交的反馈"),
  },
  {
    to: "/admin/jobs",
    icon: CalendarClock,
    label: $t("后台任务"),
    hint: $t("定时运行的任务和运行记录"),
  },
  {
    to: "/admin/github-app",
    icon: Github,
    label: $t("GitHub App"),
    hint: $t("平台 App 的创建和状态"),
  },
  {
    to: "/admin/audit",
    icon: ScrollText,
    label: $t("审计日志"),
    hint: $t("管理操作记录"),
  },
];
const groups = computed(() => [
  { title: $t("用户设置"), items: SETTINGS },
  ...(props.me.role === "admin" ? [{ title: $t("管理"), items: ADMIN }] : []),
]);
// One line per page; on short screens (or with 管理) the list can still scroll: bring the current page into view.
const list = ref<HTMLElement>();
onMounted(() => list.value?.querySelector<HTMLElement>("[aria-current=page]")?.scrollIntoView?.({ block: "nearest" }));
const name = computed(
  () => props.me.display_name || props.me.email.split("@")[0],
);
</script>

<template>
  <nav
    :aria-label="$t('设置')"
    class="flex h-full w-[264px] shrink-0 flex-col border-r bg-sidebar"
  >
    <div class="flex h-14 items-center gap-2.5 px-[18px] font-semibold">
      <Logo class="size-5" />
      Agent Teams
    </div>
    <div ref="list" class="flex min-h-0 flex-1 flex-col overflow-y-auto px-3 pb-3">
      <RouterLink
        :to="boardLink(me.id, backTarget(lastProject))"
        class="flex h-9 shrink-0 items-center gap-2.5 rounded-lg px-2.5 text-[#4A4843] hover:bg-accent/60"
        @click="emit('navigate')"
      >
        <ArrowLeft class="size-4" :stroke-width="1.8" />
        {{ $t("返回项目") }}
      </RouterLink>
      <template v-for="g in groups" :key="g.title">
        <span class="block px-2.5 pb-1.5 pt-4 text-xs text-muted-foreground">{{
          g.title
        }}</span>
        <RouterLink
          v-for="i in g.items"
          :key="i.to"
          v-slot="{ href, navigate, isActive }"
          :to="i.to"
          custom
        >
          <a
            :href="href"
            :title="i.hint"
            :aria-current="isActive ? 'page' : undefined"
            :class="
              cn(
                'flex h-8 shrink-0 items-center gap-2.5 rounded-lg px-2.5 text-sm',
                isActive ? 'bg-accent font-semibold' : 'hover:bg-accent/60',
              )
            "
            @click="
              (e) => {
                navigate(e);
                emit('navigate');
              }
            "
          >
            <component :is="i.icon" class="size-4 shrink-0" :stroke-width="1.8" />
            <span class="truncate">{{ i.label }}</span>
          </a>
        </RouterLink>
      </template>
    </div>
    <div class="flex items-center gap-2.5 border-t p-3">
      <Initial :name="name" bg="#F4E3D7" fg="#A24E1E" :size="32" round />
      <span class="flex flex-col">
        <span class="text-[13px]">{{ name }}</span>
        <span class="text-[11px] text-muted-foreground">{{
          me.role === "admin" ? $t("管理员") : $t("成员")
        }}</span>
      </span>
    </div>
  </nav>
</template>
