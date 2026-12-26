// Display mapping for a thread's state on screen: reads `ThreadView.phase` computed by the server
// (server/internal/core/phase.go PhaseOf) and maps it to list group, row/header mark and bottom chat line.
// Pure and unit-tested.
import { $t } from "@/i18n";
import type { QuestionView, ThreadPhase as ServerPhase, ThreadView } from "@/api/views";
import { isWaking, isWorking, liveLine } from "./live";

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

const PHASE_DISPLAY: Record<string, PhaseDisplay> = {
  archived: { id: "archived", group: "archived", mark: "archived" },
  done: { id: "done", group: "done", mark: "done" },
  failed: { id: "failed", group: "done", mark: "failed" },
  resolved: { id: "resolved", group: "done", mark: "resolved" },
  finished: { id: "finished", group: "done", mark: "finished" },
  paused: { id: "paused", group: "idle", mark: "paused" },
  reminded: { id: "reminded", group: "waiting", mark: "wait" },
  acceptance: { id: "acceptance", group: "waiting", mark: "wait", label: $t("待验收") },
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

/** Effective delivery mode: server `ThreadView.delivery.value` when present, else project `merge_policy`. */
export const effectiveDelivery = (t: { delivery?: { value?: string } | null; merge_policy?: string }): string =>
  t.delivery?.value || t.merge_policy || "pr";

/** A thread in review waits on the user only under manual delivery or after a failed merge. */
export const awaitsAcceptance = (t: Pick<ThreadView, "status" | "merge_policy" | "merge_error"> & { delivery?: ThreadView["delivery"] }): boolean =>
  t.status === "review" && (effectiveDelivery(t) === "manual" || Boolean(t.merge_error));

export const REVIEW_LINE: Record<string, string> = {
  pr: $t("等检查通过"),
  auto: $t("检查通过后自动合并"),
  manual: $t("等你验收"),
  report: $t("交报告"),
};

export function reviewLine(t: Pick<ThreadView, "merge_policy"> & { delivery?: ThreadView["delivery"]; pr_state?: string | null }): string {
  if (t.pr_state === "merged") return $t("已合并，等组长收尾");
  return REVIEW_LINE[effectiveDelivery(t)] ?? REVIEW_LINE.pr;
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
      | "members"
      | "counts"
      | "merge_policy"
      | "merge_error"
      | "queue_position"
      | "pause_reason"
      | "pr_number"
      | "pr_state"
      | "solo"
    >
  >;

const toDisplay = (d: PhaseDisplay, note: string, serverLabel?: string): ThreadPhase => ({
  id: d.id,
  group: d.group,
  mark: d.mark,
  label: d.label ?? (serverLabel ? $t(serverLabel) : MARK_LABEL[d.mark]),
  note,
});

/** Minimal status-only fallback when an older server or minimal fixture omitted `ThreadView.phase`. */
function statusFallback(t: PhaseInput, hasWaitingCard: boolean): ThreadPhase {
  if (t.status === "archived") return toDisplay(PHASE_DISPLAY.archived, "");
  if (t.status === "done") return toDisplay(t.solo ? PHASE_DISPLAY.resolved : PHASE_DISPLAY.done, "");
  if (t.status === "failed") return toDisplay(PHASE_DISPLAY.failed, "");
  if (t.status === "paused") return toDisplay(PHASE_DISPLAY.paused, pauseLine(t.pause_reason ?? ""));
  if (t.status === "queued") {
    const note = t.queue_position ? $t("排队中，前面还有 {queue_position} 个", { queue_position: t.queue_position }) : $t("排队等节点");
    return toDisplay(PHASE_DISPLAY.queued, note);
  }
  if (t.status === "review") {
    const manual = effectiveDelivery(t) === "manual" || Boolean(t.merge_error);
    if (manual) return toDisplay(PHASE_DISPLAY.acceptance, t.merge_error ? $t("合并失败，等你处理") : $t("等你验收"));
    return toDisplay(PHASE_DISPLAY.checks, reviewLine({ merge_policy: t.merge_policy ?? "pr", delivery: t.delivery, pr_state: t.pr_state }));
  }
  if (t.status === "waiting" || (t.counts?.waiting ?? 0) > 0 || hasWaitingCard) {
    const line =
      t.members && t.counts
        ? liveLine({ status: t.status, pause_reason: t.pause_reason ?? "", pr_number: t.pr_number ?? null, members: t.members, counts: t.counts })
        : "";
    return toDisplay(PHASE_DISPLAY.asking, line || $t("等你处理"));
  }
  return toDisplay(PHASE_DISPLAY.working, $t("进行中"));
}

/** Maps `ThreadView.phase` from the server to display fields (with a minimal status fallback when `phase` is absent). */
export function threadPhase(t: PhaseInput, waiting?: Map<number, QuestionView>): ThreadPhase {
  const hasCard = t.no != null && Boolean(waiting?.has(t.no));
  if (!t.phase) return statusFallback(t, hasCard);
  const d = PHASE_DISPLAY[t.phase.id] ?? PHASE_DISPLAY.working;
  const group = SERVER_GROUP[t.phase.group] ?? d.group;
  if ((hasCard || (t.counts?.waiting ?? 0) > 0) && group === "active") {
    return toDisplay(PHASE_DISPLAY.asking, t.phase.note || $t("等你处理"));
  }
  return {
    id: d.id,
    group,
    mark: d.mark,
    label: d.label ?? (t.phase.label ? $t(t.phase.label) : MARK_LABEL[d.mark]),
    note: t.phase.note,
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
