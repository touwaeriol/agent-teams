// The settings and admin pages, one definition for the settings sidebar (SettingsNav) and the phone 我的 list (Me.vue).
import {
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
  type LucideIcon,
} from "lucide-vue-next";
import { $t } from "@/i18n";

export interface SettingsPage {
  to: string;
  icon: LucideIcon;
  label: string;
  hint: string;
}

export interface SettingsGroup {
  title: string;
  items: SettingsPage[];
}

const settings = (): SettingsPage[] => [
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
const adminPages = (): SettingsPage[] => [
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

/** The settings pages in groups: 用户设置, then 管理 (the /admin pages) for admins. */
export const settingsGroups = (admin: boolean): SettingsGroup[] => [
  { title: $t("用户设置"), items: settings() },
  ...(admin ? [{ title: $t("管理"), items: adminPages() }] : []),
];
