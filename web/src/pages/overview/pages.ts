import { FolderOpen, Library, Settings, Users, type LucideIcon } from "lucide-vue-next";
import { $t } from "@/i18n";

/** A project's other pages, as the home links them (buttons on wider windows, the ⋯ menu on phones). */
export const projectPages = (pid: string): { to: string; label: string; icon: LucideIcon }[] => [
  { to: `/projects/${pid}/deliverables`, label: $t("资料库"), icon: Library },
  { to: `/projects/${pid}/files`, label: $t("项目文件"), icon: FolderOpen },
  { to: `/projects/${pid}/office`, label: $t("办公室"), icon: Users },
  { to: `/projects/${pid}/settings`, label: $t("项目设置"), icon: Settings },
];
