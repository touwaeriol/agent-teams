// The project menu's items and actions (项目设置 / 置顶 / 重命名 / 归档 / 删除), shared by the sidebar's ⋯ menu (ProjectMenu) and the phone
// project list (long press, swipe), so both save and refresh the same way.
import { useQueryClient } from "@tanstack/vue-query";
import { Archive, ArchiveRestore, Pencil, Pin, PinOff, Settings, Trash2, type LucideIcon } from "lucide-vue-next";
import { useRouter } from "vue-router";
import { projects as projectActions } from "@/api/actions";
import { useAction } from "@/api/mutations";
import { keys } from "@/api/queries";
import type { ProjectView } from "@/api/views";
import { isSession } from "@/components/app/session/session";
import { $t } from "@/i18n";

export type ProjectPatch = { pinned?: boolean; archived?: boolean; name?: string };

export type ProjectCommand = "settings" | "pin" | "rename" | "archive" | "delete";

/** The menu of a project (a plain session has no 项目设置). */
export function projectMenuItems(p: Pick<ProjectView, "kind" | "pinned" | "archived">): { key: ProjectCommand; label: string; icon: LucideIcon; danger?: boolean }[] {
  return [
    ...(isSession(p) ? [] : [{ key: "settings" as const, label: $t("项目设置"), icon: Settings }]),
    { key: "pin", label: p.pinned ? $t("取消置顶") : $t("置顶"), icon: p.pinned ? PinOff : Pin },
    { key: "rename", label: $t("重命名"), icon: Pencil },
    { key: "archive", label: p.archived ? $t("恢复") : $t("归档"), icon: p.archived ? ArchiveRestore : Archive },
    { key: "delete", label: $t("删除"), icon: Trash2, danger: true },
  ];
}

export function useProjectActions() {
  const router = useRouter();
  const qc = useQueryClient();
  const update = useAction((v: { id: string; body: ProjectPatch }) => projectActions.update(v.id, v.body), {
    invalidate: [keys.projects, keys.myWaiting],
    onSuccess: (_d, v) => void qc.invalidateQueries({ queryKey: keys.project(v.id) }),
  });
  const remove = useAction((id: string) => projectActions.remove(id), {
    invalidate: [keys.projects, keys.myWaiting],
    success: $t("项目已删除"),
    onSuccess: () => void router.push("/projects"),
  });
  const openSettings = (id: string) => void router.push(`/projects/${id}/settings`);
  return { update, remove, openSettings };
}
