// Renaming a thread or a project / session (InlineTitle's save): errors such as 409 (the name is
// taken) come up as a toast; the title is never numbered automatically.
import { $t } from "@/i18n";
import { projects, threads } from "@/api/actions";
import { useAction } from "@/api/mutations";
import { keys } from "@/api/queries";
import type { ProjectView, ThreadView } from "@/api/views";

export const useRenameThread = (thread: () => ThreadView) =>
  useAction((title: string) => threads.update(thread().id, { title }), {
    invalidate: () => [keys.threads(thread().project_id), keys.thread(thread().id)],
    success: $t("已重命名"),
  });

export const useRenameProject = (project: () => Pick<ProjectView, "id">) =>
  useAction((name: string) => projects.update(project().id, { name }), {
    invalidate: () => [keys.projects, keys.project(project().id)],
    success: $t("已重命名"),
  });
