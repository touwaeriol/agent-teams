// Display mapping for a thread's state on screen: reads `ThreadView.phase` and `ThreadView.delivery.value`
// computed by the server (server/internal/core/phase.go PhaseOf) and maps them to list group, row/header mark
// and bottom chat line. Only for a server from before `phase` does it look at `merge_policy`. Pure and unit-tested.
import { $t, serverText } from "@/i18n";
import type { QuestionView, ThreadDelivery, ThreadPhase as ServerPhase, ThreadView } from "@/api/views";
import { isWaking, isWorking } from "./live";

export type ListGroupId = "waiting" | "active" | "idle" | "done" | "archived";

/**
 * The list's groups. "idle" holds paused threads and reads 已暂停 (the id stays "idle"
 * so folds remembered in localStorage keep working).
 */
export const LIST_GROUPS: { id: ListGroupId; label: string }[] = [
  { id: "waiting", label: $t("等你处理") },
  { id: "active", label: $t("进行中") },
  { id: "idle", label: $t("已暂停") },
  { id: "done", label: $t("已完成") },
  { id: "archived", label: $t("已归档") },
];

/** The round mark before a row and in the open thread's header. */
export type RowMark = "wait" | "working" | "idle" | "queued" | "paused" | "done" | "failed" | "archived" | "finished" | "resolved";

export const MARK_LABEL: Record<RowMark, string> = {
  wait: $t("等你处理"),
  working: $t("进行中"),
  idle: $t("等组长收尾"),
  queued: $t("排队中"),
  paused: $t("已暂停"),
  done: $t("已完成"),
  failed: $t("失败"),
  archived: $t("已归档"),
  finished: $t("已完成"),
  resolved: $t("已解决"),
};

export type PhaseId =
  | "archived"
  | "done"
  | "failed"
  | "reminded"
  | "acceptance"
  | "asking"
  | "idle"
  | "lead_idle"
  | "stalled"
  | "finished"
  | "resolved"
  | "queued"
  | "working"
  | "tasks"
  | "runs"
  | "merging"
  | "scheduled"
  | "bg_tasks"
  | "reading"
  | "lead_queued"
  | "lead_waiting"
  | "lead_down"
  | "checks"
  | "finishing"
  | "paused";

export interface ThreadPhase {
  id: PhaseId;
  group: ListGroupId;
  mark: RowMark;
  /** The state's name, the same wherever the thread shows. */
  label: string;
  /** What it is waiting on / doing, in a few words ("" when finished). */
  note: string;
}

const SERVER_GROUP: Record<ServerPhase["group"], ListGroupId> = {
  waiting: "waiting",
  active: "active",
  paused: "idle",
  done: "done",
  archived: "archived",
};

interface PhaseDisplay {
  id: PhaseId;
  group: ListGroupId;
  mark: RowMark;
  label?: string;
}

/** Single display name for any state waiting on the user's acceptance. */
export const ACCEPTANCE_LABEL = $t("等你验收");

const PHASE_DISPLAY: Record<string, PhaseDisplay> = {
  archived: { id: "archived", group: "archived", mark: "archived" },
  done: { id: "done", group: "done", mark: "done" },
  failed: { id: "failed", group: "done", mark: "failed" },
  resolved: { id: "resolved", group: "done", mark: "resolved" },
  finished: { id: "finished", group: "done", mark: "finished" },
  paused: { id: "paused", group: "idle", mark: "paused" },
  reminded: { id: "reminded", group: "waiting", mark: "wait" },
  acceptance: { id: "acceptance", group: "waiting", mark: "wait", label: ACCEPTANCE_LABEL },
  asking: { id: "asking", group: "waiting", mark: "wait" },
  lead_down: { id: "lead_down", group: "waiting", mark: "wait" },
  stalled: { id: "stalled", group: "waiting", mark: "wait" },
  queued: { id: "queued", group: "active", mark: "queued" },
  lead_queued: { id: "lead_queued", group: "active", mark: "queued", label: $t("排队中") },
  idle: { id: "idle", group: "active", mark: "idle" },
  checks: { id: "checks", group: "active", mark: "working" },
  merged_waiting: { id: "merging", group: "active", mark: "working" },
  finishing: { id: "finishing", group: "active", mark: "working" },
  working: { id: "working", group: "active", mark: "working" },
  tasks: { id: "tasks", group: "active", mark: "working" },
  runs: { id: "runs", group: "active", mark: "working" },
  merging: { id: "merging", group: "active", mark: "working" },
  scheduled: { id: "scheduled", group: "active", mark: "working" },
  bg_tasks: { id: "bg_tasks", group: "active", mark: "working" },
  reading: { id: "reading", group: "active", mark: "working" },
  lead_waiting: { id: "lead_waiting", group: "active", mark: "working" },
  lead_idle: { id: "lead_idle", group: "active", mark: "working" },
};

/** What acceptance depends on. */
export type ReviewInput = Pick<ThreadView, "status"> & Partial<Pick<ThreadView, "phase" | "delivery" | "merge_policy" | "merge_error">>;

/** Its PR waits for the user, for checks or for the merge: the server refuses 解决, and 归档 would leave the PR behind. */
export const prWaits = (t: { status: ThreadView["status"]; pr_state?: string | null }): boolean =>
  t.pr_state === "accepting" || (t.status === "review" && t.pr_state !== "merged" && t.pr_state !== "closed");

/** How the thread's work is delivered; a server from before `phase` and `delivery` says it in merge_policy. */
const deliveryMode = (t: Partial<Pick<ThreadView, "phase" | "delivery" | "merge_policy">>): ThreadDelivery["value"] | undefined =>
  t.delivery?.value ?? (t.phase ? undefined : t.merge_policy);

/** Whether the thread waits on the user's acceptance: the server's word, worked out only when an older one gives none. */
export const awaitsAcceptance = (t: ReviewInput): boolean =>
  t.phase ? t.phase.id === "acceptance" : t.status === "review" && (deliveryMode(t) === "manual" || Boolean(t.merge_error));

export const REVIEW_LINE: Record<ThreadDelivery["value"], string> = {
  pr: $t("等检查通过"),
  auto: $t("检查通过后由组长合并"),
  manual: ACCEPTANCE_LABEL,
  report: $t("交报告"),
};

export function reviewLine(t: Omit<ReviewInput, "status"> & { pr_state?: string | null }): string {
  if (t.pr_state === "merged") return $t("已合并，等组长收尾");
  return REVIEW_LINE[deliveryMode(t) ?? "pr"] ?? REVIEW_LINE.pr;
}

const PAUSE_REASONS: Record<string, string> = { user: $t("已暂停"), rate_limit: $t("Claude 使用限额用完，已暂停") };

export function pauseLine(reason: string): string {
  if (!reason) return $t("已暂停");
  return PAUSE_REASONS[reason] ?? $t("已暂停：{reason}", { reason });
}

export type PhaseInput = Pick<ThreadView, "status"> &
  Partial<
    Pick<
      ThreadView,
      | "no"
      | "phase"
      | "delivery"
      | "merge_policy"
      | "members"
      | "counts"
      | "merge_error"
      | "queue_position"
      | "pause_reason"
      | "pr_number"
      | "pr_state"
      | "solo"
    >
  >;

const toDisplay = (d: PhaseDisplay, note: string): ThreadPhase => ({ ...d, label: d.label ?? MARK_LABEL[d.mark], note });

/** The phase of a thread whose server is from before `phase`: from its status alone. */
function olderPhase(t: PhaseInput, hasCard: boolean): ThreadPhase {
  if (awaitsAcceptance(t)) return toDisplay(PHASE_DISPLAY.acceptance, reviewLine(t));
  if (t.status === "waiting" || hasCard) return toDisplay(PHASE_DISPLAY.asking, "");
  if (t.status === "review") return toDisplay(PHASE_DISPLAY.checks, reviewLine(t));
  return toDisplay(PHASE_DISPLAY[t.status === "done" && t.solo ? "resolved" : t.status] ?? PHASE_DISPLAY.working, "");
}

/** Maps `ThreadView.phase` from the server directly to display fields. */
export function threadPhase(t: PhaseInput, waiting?: Map<number, QuestionView>): ThreadPhase {
  const hasCard = t.no != null && Boolean(waiting?.has(t.no));
  if (!t.phase) return olderPhase(t, hasCard);
  const d = PHASE_DISPLAY[t.phase.id] ?? PHASE_DISPLAY.working;
  const group = SERVER_GROUP[t.phase.group] ?? d.group;
  const note = serverText(t.phase.note_text, t.phase.note);
  if ((hasCard || (t.counts?.waiting ?? 0) > 0) && group === "active") {
    return toDisplay(PHASE_DISPLAY.asking, note || $t("等你处理"));
  }
  return {
    id: d.id,
    group,
    // A lead that just went down is still 进行中 (the server's grace): nothing for the user yet.
    mark: d.mark === "wait" && group !== "waiting" ? "working" : d.mark,
    label: d.label ?? serverText({ key: t.phase.label }, MARK_LABEL[d.mark]),
    note,
  };
}

/** The quiet line at the bottom of a thread's chat while it is going (null when there is nothing to say). */
export function phaseLine(t: PhaseInput): { text: string; spin: boolean } | null {
  const p = threadPhase(t);
  const lead = t.members?.find((m) => m.tier === "lead");
  const leadLine = (): { text: string; spin: boolean } | null => {
    if (lead && isWaking(lead)) return { text: $t("正在唤醒组长…"), spin: true };
    if (lead && isWorking(lead)) return { text: $t("组长正在回复…"), spin: true };
    return null;
  };
  switch (p.id) {
    case "paused":
      return { text: t.solo ? $t("会话已暂停") : $t("任务已暂停"), spin: false };
    case "queued":
      return {
        text: t.queue_position ? $t("排队中，前面还有 {queue_position} 个", { queue_position: t.queue_position }) : $t("排队中，等节点空出来"),
        spin: true,
      };
    case "working":
      return leadLine() ?? { text: $t("成员正在干活…"), spin: true };
    case "tasks":
    case "runs":
    case "merging":
    case "scheduled":
    case "bg_tasks":
    case "lead_waiting":
    case "lead_queued":
      return { text: p.note, spin: true };
    case "reading":
      return { text: $t("组长正在阅读任务…"), spin: true };
    case "lead_down":
      return { text: p.note, spin: false };
    case "finishing":
      return leadLine() ?? { text: p.note, spin: true };
    case "checks":
      return { text: t.pr_number ? `PR #${t.pr_number} ${p.note}` : p.note, spin: true };
    case "idle":
    case "lead_idle":
    case "stalled":
      return { text: p.note, spin: false };
    case "asking":
    case "reminded":
      return t.status === "running" || t.status === "waiting" ? leadLine() : null;
    default:
      return null;
  }
}
