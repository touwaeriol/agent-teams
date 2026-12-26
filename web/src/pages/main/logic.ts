import { $t } from "@/i18n";
import type { CoordinatorView, QuestionView, ThreadView } from "@/api/views";
import type { ThreadViewId } from "@/components/app/threadMenu";
import type { OverviewTab } from "@/lib/overviewTab";
import { awaitsAcceptance } from "@/lib/present";
import { personName } from "@/lib/people";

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
  if (!c?.employee.node) return { tone: "#B7B3AA", text: $t("{name} 待命", { name }) };
  if (!c.employee.node.online) return { tone: "#B42318", text: $t("{name} 离线", { name }) };
  return { tone: "#2E7D4F", text: $t("{name} 在线", { name }) };
}

/** Threads waiting on the user (open questions + PRs to accept) and the first such thread. */
export function waitingSummary(threads: ThreadView[]): { count: number; first: ThreadView | undefined } {
  const count = threads.reduce((n, t) => n + t.counts.waiting + (awaitsAcceptance(t) ? 1 : 0), 0);
  return { count, first: threads.find((t) => t.counts.waiting > 0 || awaitsAcceptance(t)) };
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
