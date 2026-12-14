// Status → left-swipe actions for a thread row (#161). Pure and table-driven. Keys run from the right edge inward
// (SwipeRow lays the trailing side out right to left), so the first key is the main action next to the finger and the
// one a full swipe runs. On screen, left to right:
// - active (进行中 / 已暂停, unfinished and not waiting on the user): [置顶, 归档, 已解决(full)]
// - review (待验收, open PR): [置顶, 归档, 验收通过(no full, confirm first)]
// - waiting (waiting / failed, or open user card / reminder / down lead): [置顶, 归档], no full swipe
// - done (已完成): [置顶, 重新打开, 归档(full)]
// - archived (已归档): [取消归档(full)]
// Text only, no icons; the row's ⋯ keeps the full menu. Right swipe is empty everywhere; delete never appears here.
import type { QuestionView, ThreadStatus } from "@/api/views";
import type { SwipeAction } from "@/components/common/SwipeRow.vue";
import { $t } from "@/i18n";
import { threadPhase, type PhaseInput } from "@/lib/phase";

export type ThreadSwipeKey = "resolve" | "accept" | "archive" | "reopen" | "unarchive" | "pin";
export type ThreadSwipeKind = "active" | "review" | "waiting" | "done" | "archived";

export type ThreadSwipeInput = { status: ThreadStatus; pinned_at?: string | null; pr_state?: string | null } & Partial<PhaseInput>;

interface SwipeSpec {
  keys: readonly ThreadSwipeKey[];
  fullSwipe: boolean;
}

export const SWIPE_BY_KIND: Record<ThreadSwipeKind, SwipeSpec> = {
  active: { keys: ["resolve", "archive", "pin"], fullSwipe: true },
  review: { keys: ["accept", "archive", "pin"], fullSwipe: false },
  waiting: { keys: ["archive", "pin"], fullSwipe: false },
  done: { keys: ["archive", "reopen", "pin"], fullSwipe: true },
  archived: { keys: ["unarchive"], fullSwipe: true },
};

const hasPhaseInput = (t: ThreadSwipeInput): t is ThreadSwipeInput & PhaseInput => Array.isArray(t.members) && Boolean(t.counts);

export function threadSwipeKind(t: ThreadSwipeInput, waiting?: Map<number, QuestionView>): ThreadSwipeKind {
  if (t.status === "archived") return "archived";
  if (t.status === "review" && t.pr_state !== "merged" && t.pr_state !== "closed") {
    return t.pr_state === "accepting" ? "waiting" : "review";
  }
  if (t.status === "failed" || t.status === "waiting") return "waiting";
  if (hasPhaseInput(t) && threadPhase(t, waiting).group === "waiting") return "waiting";
  if (t.status === "done") return "done";
  return "active";
}

const LABELS: Record<ThreadSwipeKey, (pinned: boolean) => string> = {
  resolve: () => $t("已解决"),
  accept: () => $t("验收通过"),
  archive: () => $t("归档"),
  reopen: () => $t("重新打开"),
  unarchive: () => $t("取消归档"),
  pin: (pinned) => (pinned ? $t("取消置顶") : $t("置顶")),
};
const COLORS: Record<ThreadSwipeKey, string> = {
  resolve: "#2E7D50",
  accept: "#2E7D50",
  archive: "#8E8E93",
  reopen: "#2F6FDB",
  unarchive: "#2F6FDB",
  pin: "#C8622A",
};

export function threadSwipeActions(t: ThreadSwipeInput, waiting?: Map<number, QuestionView>): SwipeAction[] {
  const spec = SWIPE_BY_KIND[threadSwipeKind(t, waiting)];
  const pinned = Boolean(t.pinned_at);
  return spec.keys.map((key, i) => ({ key, label: LABELS[key](pinned), color: COLORS[key], fullSwipe: i === 0 && spec.fullSwipe }));
}
