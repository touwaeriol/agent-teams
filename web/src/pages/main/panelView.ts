// Two views of the project's tasks in the right panel (and phone overview sheet): 里程碑 and 全部任务.
import { shallowReactive } from "vue";
import type { MilestoneList, ProjectView } from "@/api/views";
import { $t } from "@/i18n";
import { readLocal, writeLocal } from "@/lib/persist";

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

/** What is remembered of the panel beside the chat: whether it is open, and the tab picked in it (none picked: the caller's default). */
export interface PanelMemory {
  open: boolean;
  view?: PanelView;
}

/** The user id while the signed-in user is not known yet: nothing opens by itself for it, and nothing is stored. */
export const ANON = "anon";
export const panelKeyOf = (userId: string, pid: string) => `at:task-panel:${userId}:${pid}`;
export const isPanelView = (v: unknown): v is PanelView => PANEL_VIEWS.some((x) => x.id === v);

/** This page's changes, over what storage holds (reactive: the board and the phone sheet show the same tab). */
const memory = shallowReactive(new Map<string, PanelMemory>());

function stored(key: string): Partial<PanelMemory> {
  try {
    const v = JSON.parse(readLocal(key) ?? "{}") as Record<string, unknown> | null;
    return { ...(typeof v?.open === "boolean" && { open: v.open }), ...(isPanelView(v?.view) && { view: v.view }) };
  } catch {
    return {};
  }
}

/** Open unless the user closed it. */
export function panelMemory(userId: string, pid: string): PanelMemory {
  const key = panelKeyOf(userId, pid);
  return memory.get(key) ?? (userId === ANON ? { open: false } : { open: true, ...stored(key) });
}

export function rememberPanel(userId: string, pid: string, change: Partial<PanelMemory>): void {
  const key = panelKeyOf(userId, pid);
  const next = { ...panelMemory(userId, pid), ...change };
  memory.set(key, next);
  if (userId !== ANON) writeLocal(key, JSON.stringify(next));
}

/** Forgets the in-memory changes (tests: a fresh page that only has localStorage). */
export const resetPanelMemory = () => memory.clear();
