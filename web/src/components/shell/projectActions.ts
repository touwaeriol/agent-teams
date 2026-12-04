// The project menu's actions (置顶 / 重命名 / 归档 / 删除), shared by the sidebar's ⋯ menu (ProjectMenu) and the phone
// project list (long press, swipe), so both save and refresh the same way.
import { useQueryClient } from "@tanstack/vue-query";
import { useRouter } from "vue-router";
import { projects as projectActions } from "@/api/actions";
import { useAction } from "@/api/mutations";
import { keys } from "@/api/queries";
import { $t } from "@/i18n";

export type ProjectPatch = { pinned?: boolean; archived?: boolean; name?: string };

export function useProjectActions() {
  const router = useRouter();
  const qc = useQueryClient();
  const update = useAction((v: { id: string; body: ProjectPatch }) => projectActions.update(v.id, v.body), {
    invalidate: [keys.projects],
    onSuccess: (_d, v) => void qc.invalidateQueries({ queryKey: keys.project(v.id) }),
  });
  const remove = useAction((id: string) => projectActions.remove(id), {
    invalidate: [keys.projects],
    success: $t("项目已删除"),
    onSuccess: () => void router.push("/projects"),
  });
  return { update, remove };
}
