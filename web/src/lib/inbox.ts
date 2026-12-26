// 待处理: what waits on the user across every project (server WaitingItems: questions, approvals,
// acceptances, AI requests, milestone drafts, reminders, stalled/failed threads, down leads), newest first.
import type { RouteLocationRaw } from "vue-router";
import type { ProjectView, QuestionView, ThreadView, WaitingItem } from "@/api/views";
import { homeOf } from "@/components/app/session/session";
import { approvalCommand, showReviewCard } from "./present";
import { cardLink, landingCard } from "./pending";

export interface Waiting {
  questions?: QuestionView[] | null;
  reviews?: ThreadView[] | null;
  items?: WaitingItem[] | null;
}

export type InboxItem =
  | { kind: "question"; key: string; project: ProjectView; at: string; question: QuestionView }
  | { kind: "review"; key: string; project: ProjectView; at: string; thread: ThreadView };

/** Projects with something waiting (the list's own count), so only those are asked for details. */
export const projectsWaiting = (projects: ProjectView[]) => projects.filter((p) => p.waiting > 0 && !p.archived);

/** Synthesizes server-shaped WaitingItem[] when an older server or test fixture sent only questions + reviews. */
function legacyWaitingItems(w: Waiting | undefined, project?: Pick<ProjectView, "id" | "name" | "kind">, threads: ThreadView[] = []): WaitingItem[] {
  if (!w) return [];
  const pid = project?.id ?? "";
  const pname = project?.name ?? "";
  const session = project?.kind === "session";
  const byNo = new Map(threads.map((t) => [t.no, t]));
  const byId = new Map(threads.map((t) => [t.id, t]));
  const items: WaitingItem[] = [];
  for (const q of w.questions ?? []) {
    if (q.audience !== "user" || q.status !== "open") continue;
    const t = q.thread_no != null ? byNo.get(q.thread_no) : undefined;
    const cid = q.conversation_id || t?.id || "";
    const kind = q.kind === "approval" ? "approval" : "question";
    const title = kind === "approval" ? q.text || approvalCommand(q) : (q.detail?.questions?.[0]?.question || q.text);
    const base = session ? `/sessions/${pid}` : q.thread_no != null ? `/projects/${pid}/threads/${q.thread_no}` : `/projects/${pid}`;
    items.push({
      id: `q:${cid}:${q.id}`,
      kind,
      project_id: pid,
      project_name: pname,
      thread_no: q.thread_no ?? null,
      thread_title: t?.title ?? "",
      conversation_id: cid,
      question_id: q.id,
      title,
      detail: `${q.asker} ${kind === "approval" ? "请求确认" : "提问"}`,
      url: `${base}?card=${q.id}`,
      at: q.created_at,
    });
  }
  const reviews = new Map<string, ThreadView>();
  for (const t of w.reviews ?? []) reviews.set(t.id, byId.get(t.id) ?? t);
  for (const t of threads) if (showReviewCard(t)) reviews.set(t.id, t);
  for (const t of reviews.values()) {
    if (!showReviewCard(t)) continue;
    const tp = pid || t.project_id;
    items.push({
      id: `review:${t.id}`,
      kind: "acceptance",
      project_id: tp,
      project_name: pname,
      thread_no: t.no,
      thread_title: t.title,
      conversation_id: t.id,
      question_id: null,
      title: t.title,
      detail: t.merge_error ? `合并未完成，等你处理：${t.merge_error}` : "PR 已就绪，等你验收合并",
      url: `/projects/${tp}/threads/${t.no}?card=review`,
      at: t.status_since ?? t.last_activity_at ?? t.updated_at,
    });
  }
  return items.sort((a, b) => b.at.localeCompare(a.at));
}

/** Normalized WaitingItem[] of one project's waiting payload: server items when present, else synthesized from questions + reviews. */
export function waitingItemsOf(w: Waiting | undefined, project?: Pick<ProjectView, "id" | "name" | "kind">, threads: ThreadView[] = []): WaitingItem[] {
  if (Array.isArray(w?.items)) return w.items;
  return legacyWaitingItems(w, project, threads);
}

/** How many things wait on the user in one project's details (server items when present, else open user questions + threads to accept). */
export const waitingCount = (w: Waiting | undefined): number =>
  Array.isArray(w?.items) ? w.items.length : (w?.questions ?? []).filter((q) => q.audience === "user" && q.status === "open").length + (w?.reviews?.length ?? 0);

/** The inbox badge: the items the inbox lists, a project whose details are not in yet counted by its own number. */
export const inboxBadge = (entries: { project: Pick<ProjectView, "waiting">; waiting: Waiting | undefined }[]) =>
  entries.reduce((n, e) => n + (e.waiting ? waitingCount(e.waiting) : e.project.waiting), 0);

/** Every waiting item of the given projects (legacy QuestionView / ThreadView shape), newest first. */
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

/** Where a project's waiting badge leads: the newest server waiting item's url, else its newest card / review, else the project. */
export function waitingLanding(project: Pick<ProjectView, "id" | "kind">, w: Waiting | undefined): RouteLocationRaw {
  if (Array.isArray(w?.items)) {
    const url = w.items[0]?.url;
    if (!url) return homeOf(project);
    const q = url.indexOf("?");
    if (q < 0) return url;
    return { path: url.slice(0, q), query: Object.fromEntries(new URLSearchParams(url.slice(q + 1))) };
  }
  const q = landingCard(w?.questions ?? undefined);
  if (q) return cardLink(q, project);
  const review = w?.reviews?.[0];
  return review && project.kind !== "session" ? `/projects/${project.id}/threads/${review.no}` : homeOf(project);
}
