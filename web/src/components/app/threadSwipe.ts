// Status → left-swipe actions for a thread row (#161). Pure and table-driven:
// - active (进行中 / 已暂停, unfinished and not waiting on the user): [已解决(full), 归档, 置顶, 更多]
// - review (待验收, open PR): [验收通过(no full, confirm first), 归档, 置顶, 更多]
// - waiting (waiting / failed, or open user card / reminder / down lead): [归档, 置顶, 更多], no full swipe
// - done (已完成): [归档(full), 重新打开, 置顶, 更多]
// - archived (已归档): [取消归档(full), 更多]
// Right swipe is intentionally empty everywhere; delete never appears in swipe buttons.
import { Archive, ArchiveRestore, CircleCheck, MoreHorizontal, Pin, PinOff, RotateCcw } from "lucide-vue-next";
import type { QuestionView, ThreadStatus } from "@/api/views";
import type { SwipeAction } from "@/components/common/SwipeRow.vue";
import { $t } from "@/i18n";
import { threadPhase, type PhaseInput } from "@/lib/phase";

export type ThreadSwipeKey = "resolve" | "accept" | "archive" | "reopen" | "unarchive" | "pin" | "more";
export type ThreadSwipeKind = "active" | "review" | "waiting" | "done" | "archived";

export type ThreadSwipeInput = { status: ThreadStatus; pinned_at?: string | null; pr_state?: string | null } & Partial<PhaseInput>;

interface SwipeSpec {
  keys: readonly ThreadSwipeKey[];
  fullSwipe: boolean;
}

export const SWIPE_BY_KIND: Record<ThreadSwipeKind, SwipeSpec> = {
  active: { keys: ["resolve", "archive", "pin", "more"], fullSwipe: true },
  review: { keys: ["accept", "archive", "pin", "more"], fullSwipe: false },
  waiting: { keys: ["archive", "pin", "more"], fullSwipe: false },
  done: { keys: ["archive", "reopen", "pin", "more"], fullSwipe: true },
  archived: { keys: ["unarchive", "more"], fullSwipe: true },
};

const COLORS = {
  ok: "#2E7D50",
  archive: "#8E8E93",
  blue: "#2F6FDB",
  pin: "#C8622A",
  more: "#6B6862",
} as const;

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

function buildAction(key: ThreadSwipeKey, pinned: boolean, fullSwipe: boolean): SwipeAction {
  switch (key) {
    case "resolve":
      return { key, label: $t("已解决"), icon: CircleCheck, color: COLORS.ok, fullSwipe };
    case "accept":
      return { key, label: $t("验收通过"), icon: CircleCheck, color: COLORS.ok, fullSwipe };
    case "archive":
      return { key, label: $t("归档"), icon: Archive, color: COLORS.archive, fullSwipe };
    case "reopen":
      return { key, label: $t("重新打开"), icon: RotateCcw, color: COLORS.blue, fullSwipe };
    case "unarchive":
      return { key, label: $t("取消归档"), icon: ArchiveRestore, color: COLORS.blue, fullSwipe };
    case "pin": {
      const label = pinned ? $t("取消置顶") : $t("置顶");
      return { key, label, icon: pinned ? PinOff : Pin, color: COLORS.pin, fullSwipe };
    }
    case "more":
      return { key, label: $t("更多"), icon: MoreHorizontal, color: COLORS.more, fullSwipe };
  }
}

export function threadSwipeActions(t: ThreadSwipeInput, waiting?: Map<number, QuestionView>): SwipeAction[] {
  const spec = SWIPE_BY_KIND[threadSwipeKind(t, waiting)];
  const pinned = Boolean(t.pinned_at);
  return spec.keys.map((key, i) => buildAction(key, pinned, i === 0 ? spec.fullSwipe : false));
}
