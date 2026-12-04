// 待处理: what waits on the user across every project (open questions and approvals addressed to
// the user, threads waiting for acceptance), newest first. Pure: inbox.test.ts.
import type { RouteLocationRaw } from "vue-router";
import type { ProjectView, QuestionView, ThreadView } from "@/api/views";
import { homeOf } from "@/components/app/session/session";
import { cardLink, landingCard } from "./pending";

export interface Waiting {
  questions: QuestionView[] | null;
  reviews: ThreadView[] | null;
}

export type InboxItem =
  | { kind: "question"; key: string; project: ProjectView; at: string; question: QuestionView }
  | { kind: "review"; key: string; project: ProjectView; at: string; thread: ThreadView };

/** Projects with something waiting (the list's own count), so only those are asked for details. */
export const projectsWaiting = (projects: ProjectView[]) => projects.filter((p) => p.waiting > 0 && !p.archived);

/** How many things wait in total (the sidebar's 收件箱 badge, ProjectSidebar). */
export const inboxCount = (projects: ProjectView[]) => projectsWaiting(projects).reduce((n, p) => n + p.waiting, 0);

/** How many things wait on the user in one project's details (open questions to the user + threads to accept). */
export const waitingCount = (w: Waiting | undefined) =>
  (w?.questions ?? []).filter((q) => q.audience === "user" && q.status === "open").length + (w?.reviews?.length ?? 0);

/** The inbox badge: the items the inbox lists, a project whose details are not in yet counted by its own number. */
export const inboxBadge = (entries: { project: Pick<ProjectView, "waiting">; waiting: Waiting | undefined }[]) =>
  entries.reduce((n, e) => n + (e.waiting ? waitingCount(e.waiting) : e.project.waiting), 0);

/** Every waiting item of the given projects, newest first. */
export function inboxItems(entries: { project: ProjectView; waiting: Waiting | undefined }[]): InboxItem[] {
  const items: InboxItem[] = [];
  for (const { project, waiting } of entries) {
    for (const q of waiting?.questions ?? []) {
      if (q.audience === "user" && q.status === "open") items.push({ kind: "question", key: `q:${q.id}`, project, at: q.created_at, question: q });
    }
    for (const t of waiting?.reviews ?? []) items.push({ kind: "review", key: `r:${t.id}`, project, at: t.last_activity_at ?? t.updated_at, thread: t });
  }
  return items.sort((a, b) => b.at.localeCompare(a.at));
}

/** Where a project's waiting badge leads: its newest card in a chat, else the first thread to accept, else the project. */
export function waitingLanding(project: Pick<ProjectView, "id" | "kind">, w: Waiting | undefined): RouteLocationRaw {
  const q = landingCard(w?.questions ?? undefined);
  if (q) return cardLink(q, project);
  const review = w?.reviews?.[0];
  return review && project.kind !== "session" ? `/projects/${project.id}/threads/${review.no}` : homeOf(project);
}
