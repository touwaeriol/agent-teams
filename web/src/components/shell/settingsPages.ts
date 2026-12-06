// The settings and admin pages, one definition for the settings sidebar (SettingsNav) and the phone 我的 list (Me.vue).
import {
  Bell,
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
  /** The icon tile's colour in the phone 我的 list (SettingsNav draws plain icons); grey (TILE) when unset. */
  tile?: string;
}

/** The icon tile's default colour (the 管理 pages). */
export const TILE = "#8E8E93";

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
    tile: "#2E7D4F",
  },
  {
    to: "/settings/capabilities",
    icon: Puzzle,
    label: $t("技能与 MCP"),
    hint: $t("员工带上的技能和 MCP"),
    tile: "#7C5CDB",
  },
  {
    to: "/settings/workflows",
    icon: Workflow,
    label: $t("工作流程"),
    hint: $t("流程图：一件事分几步、怎么做"),
    tile: "#2F6FDB",
  },
  {
    to: "/settings/nodes",
    icon: Cpu,
    label: $t("节点"),
    hint: $t("运行成员的机器"),
    tile: "#6B6862",
  },
  {
    to: "/settings/git",
    icon: GitBranch,
    label: $t("Git 仓库"),
    hint: $t("GitHub 连接和其他 Git 仓库"),
    tile: "#E0592A",
  },
  {
    to: "/settings/servers",
    icon: Server,
    label: $t("服务器"),
    hint: $t("员工能访问的远程机器"),
    tile: "#B7590B",
  },
  {
    to: "/settings/storage",
    icon: FolderSync,
    label: $t("共享文件夹"),
    hint: $t("挂到每个节点上的持久目录"),
    tile: "#1E8C93",
  },
  {
    to: "/settings/memory",
    icon: Brain,
    label: $t("我的记忆"),
    hint: $t("所有项目共用的偏好"),
    tile: "#C2457A",
  },
  {
    to: "/settings/appearance",
    icon: Palette,
    label: $t("外观与语言"),
    hint: $t("主题和界面语言"),
    tile: "#5856D6",
  },
  {
    to: "/settings/notifications",
    icon: Bell,
    label: $t("通知"),
    hint: $t("待处理提醒、免打扰和推送设备"),
    tile: "#E67E22",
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
    hint: $t("注册、限额、语音输入和推送通知"),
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
