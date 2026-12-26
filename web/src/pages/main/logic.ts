import { $t } from "@/i18n";
import type { CoordinatorView, QuestionView } from "@/api/views";
import type { ThreadViewId } from "@/components/app/threadMenu";
import type { OverviewTab } from "@/lib/overviewTab";
import { personAction, personName } from "@/lib/people";

/** Waiting questions keyed by thread number (first open one wins), for list lines. */
export function waitingIndex(questions: QuestionView[] | undefined): Map<number, QuestionView> {
  const map = new Map<number, QuestionView>();
  for (const q of questions ?? []) if (q.thread_no !== null && !map.has(q.thread_no)) map.set(q.thread_no, q);
  return map;
}

/**
 * What the right-hand side shows: tasks by milestone (`milestones`) or full list (`threads`), the library, or nothing
 * (`none`, the default so coordinator chat gets the full page until the user opens the floating 里程碑 capsule or a task).
 */
export type SidePanel = "milestones" | "threads" | "library" | "none";

export function sidePanelOf(value: unknown): SidePanel {
  return value === "milestones" || value === "threads" || value === "library" ? value : "none";
}

/** Where a thread opens: /projects/:pid/threads/:no, plus /tasks, /deliverables or /members when that view is open over the chat. */
export function threadPath(pid: string, no: number, view?: ThreadViewId | null): string {
  return `/projects/${pid}/threads/${no}${view ? `/${view}` : ""}`;
}

export function coordinatorState(c: CoordinatorView | undefined): { tone: string; text: string } {
  const name = personName(c?.employee.name);
  if (!c?.employee.node) return { tone: "#B7B3AA", text: personAction(name, $t("待命")) };
  if (!c.employee.node.online) return { tone: "#B42318", text: personAction(name, $t("离线")) };
  return { tone: "#2E7D4F", text: personAction(name, $t("在线")) };
}

export function coordinatorBusy(c: CoordinatorView | undefined): boolean {
  const s = c?.employee.status;
  return Boolean(s && !["idle", "offline"].includes(s.state));
}

export const OVERVIEW_TABS: { id: OverviewTab; label: string }[] = [
  { id: "threads", label: $t("任务") },
  { id: "library", label: $t("资料库") },
  { id: "schedules", label: $t("定时任务") },
];
