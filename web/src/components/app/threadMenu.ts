import { $t } from "@/i18n";
import type { ThreadView } from "@/api/views";
import { awaitsAcceptance, threadPhase } from "@/lib/phase";
import { apiOrigin } from "@/lib/runtimeOrigin";

/** Views of a thread that open over the chat from the ⋯ menu. */
export type ThreadViewId = "agents" | "deliverables" | "members";

export const THREAD_VIEWS: [ThreadViewId, string][] = [
  ["agents", $t("子代理")],
  ["deliverables", $t("交付物")],
  ["members", $t("成员")],
];

/** What the menu offers for a thread in this status. 标记为已解决 is `complete` (status done). */
export function menuItems(t: Pick<ThreadView, "status"> & Partial<Pick<ThreadView, "pinned_at" | "remind_at" | "reminded_at">>): {
  complete: boolean;
  reopen: boolean;
  pause: boolean;
  resume: boolean;
  archive: boolean;
  unarchive: boolean;
  pin: boolean;
  unpin: boolean;
  remind: boolean;
  clearReminder: boolean;
} {
  return {
    complete: ["running", "waiting", "queued", "paused"].includes(t.status),
    reopen: t.status === "done" || t.status === "failed",
    pause: ["running", "waiting", "queued"].includes(t.status),
    resume: t.status === "paused",
    archive: t.status !== "archived",
    unarchive: t.status === "archived",
    pin: !t.pinned_at,
    unpin: Boolean(t.pinned_at),
    remind: t.status !== "archived",
    clearReminder: Boolean(t.remind_at || t.reminded_at),
  };
}

/** What a task's row in a list adds at the top of its menu: where to go for what waits on the user, and accepting it there. */
export function rowMenuItems(t: ThreadView): { decide: boolean; review: boolean } {
  const review = awaitsAcceptance(t) && t.pr_state !== "accepting";
  return { decide: !review && threadPhase(t).group === "waiting", review };
}

/** The thread's link to share (the panel route; narrow screens get the thread page there). */
export const threadLink = (t: Pick<ThreadView, "project_id" | "no">, origin: string = apiOrigin() || window.location.origin) =>
  `${origin}/projects/${t.project_id}/threads/${t.no}`;

/** The full-page route of a thread (在新窗口中打开 / 全屏打开). */
export const threadFullPath = (t: Pick<ThreadView, "project_id" | "no">) => `/projects/${t.project_id}/threads/${t.no}/full`;
