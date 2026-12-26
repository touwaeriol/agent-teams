// 待处理: server-driven WaitingItem list and landing target (GET /api/projects/{pid}/waiting, GET /api/me/waiting).
import type { RouteLocationRaw } from "vue-router";
import type { ProjectView, QuestionView, ThreadView, WaitingItem } from "@/api/views";
import { serverText } from "@/i18n";
import { homeOf } from "@/components/app/session/session";
import { approvalCommand, showReviewCard } from "./present";
import { cardLink, landingCard } from "./pending";

export interface Waiting {
  questions?: QuestionView[] | null;
  reviews?: ThreadView[] | null;
  items?: WaitingItem[] | null;
}

/** The acceptance item of a thread, as the server words it (core/waiting_items.go): for older servers, and while a merge that was accepted still runs. */
export function reviewItem(t: ThreadView, projectName = ""): WaitingItem {
  const text = t.merge_error ? { key: "合并未完成，等你处理：{error}", params: { error: t.merge_error } } : { key: "PR 已就绪，等你验收合并" };
  return {
    id: `review:${t.id}`,
    kind: "acceptance",
    project_id: t.project_id,
    project_name: projectName,
    thread_no: t.no,
    thread_title: t.title,
    conversation_id: t.id,
    question_id: null,
    title: t.title,
    detail: serverText(text),
    detail_text: text,
    url: `/projects/${t.project_id}/threads/${t.no}?card=review`,
    at: t.status_since ?? t.last_activity_at ?? t.updated_at,
  };
}

/** Synthesizes server-shaped WaitingItem[] for an older server, which sends bare questions + reviews without `items`. */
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
      detail: "",
      asker: q.asker,
      url: `${base}?card=${q.id}`,
      at: q.created_at,
    });
  }
  const fromWaiting = new Set((w.reviews ?? []).map((t) => t.id));
  const reviews = new Map<string, ThreadView>();
  for (const t of w.reviews ?? []) reviews.set(t.id, byId.get(t.id) ?? t);
  for (const t of threads) if (showReviewCard(t)) reviews.set(t.id, t);
  for (const t of reviews.values()) {
    if (!(fromWaiting.has(t.id) ? t.status === "review" : showReviewCard(t))) continue;
    items.push(reviewItem(pid ? { ...t, project_id: pid } : t, pname));
  }
  return items.sort((a, b) => b.at.localeCompare(a.at));
}

/** Normalized WaitingItem[] of one project's waiting payload: server `items` when present, else synthesized for an older server. */
export function waitingItemsOf(w: Waiting | undefined, project?: Pick<ProjectView, "id" | "name" | "kind">, threads: ThreadView[] = []): WaitingItem[] {
  if (Array.isArray(w?.items)) return w.items;
  return legacyWaitingItems(w, project, threads);
}

/** Server waiting count of a project's waiting payload (`items.length`). */
export const waitingCount = (w: Waiting | undefined): number => w?.items?.length ?? 0;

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
