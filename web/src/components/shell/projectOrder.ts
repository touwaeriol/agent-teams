import type { QueryClient } from "@tanstack/vue-query";
import { $t } from "@/i18n";
import { projects as projectActions } from "@/api/actions";
import { errorText } from "@/api/mutations";
import { keys } from "@/api/queries";
import type { ProjectView } from "@/api/views";
import { liveWrite } from "@/lib/liveCache";
import { toast } from "@/lib/toast";
import { applyProjectOrder } from "./projects";

const writeOrder = (qc: QueryClient, ids: readonly string[]) =>
  liveWrite<ProjectView[]>(qc, keys.projects, (old) => old && applyProjectOrder(old, ids));

/** Shows the dragged order at once and saves it; puts the old order back if saving fails. */
export async function saveProjectOrder(qc: QueryClient, before: readonly string[], ids: string[]): Promise<void> {
  writeOrder(qc, ids);
  try {
    await projectActions.reorder(ids);
  } catch (e) {
    writeOrder(qc, before);
    toast.error($t("顺序没有保存：{error}", { error: errorText(e) }));
  }
}
