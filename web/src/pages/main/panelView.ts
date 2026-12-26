// Two views of the project's tasks in the right panel (and phone overview sheet): 里程碑 and 全部任务.
import { reactive } from "vue";
import type { MilestoneList, ProjectView } from "@/api/views";
import { $t } from "@/i18n";

export type PanelView = "milestones" | "threads";
export type MilestoneState = "none" | "draft" | "ready";

export const PANEL_VIEWS: { id: PanelView; label: string }[] = [
  { id: "milestones", label: $t("里程碑") },
  { id: "threads", label: $t("全部任务") },
];

export function milestoneSummary(
  project?: Pick<ProjectView, "milestones"> | null,
  list?: MilestoneList | null,
): { state: MilestoneState; done: number; total: number } {
  if (list) {
    const items = list.items ?? [];
    return { state: list.state, done: items.filter((m) => m.status === "done").length, total: items.length };
  }
  if (project?.milestones) {
    return { state: project.milestones.state, done: project.milestones.done, total: project.milestones.total };
  }
  return { state: "none", done: 0, total: 0 };
}

const chosen = reactive<Record<string, PanelView>>({});

/** Legacy projects without milestones start on 全部任务; projects with milestones start on 里程碑. */
export const panelView = (pid: string, state: MilestoneState = "none"): PanelView =>
  chosen[pid] ?? (state === "none" ? "threads" : "milestones");

export const setPanelView = (pid: string, v: PanelView) => void (chosen[pid] = v);

export function resetPanelViews() {
  for (const k of Object.keys(chosen)) delete chosen[k];
}
