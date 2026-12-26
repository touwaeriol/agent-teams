// The one place a thread's state on screen is worked out: the panel list (group, row mark, row
// line), the open thread (header mark, the line at the bottom of the chat) and the coordinator /
// overview cards (threadKind in present.ts) all read threadPhase, so they never disagree.
// Pure and unit-tested.
import { $t } from "@/i18n";
import type { QuestionView, ThreadView } from "@/api/views";
import { isWaking, isWorking, liveLine, queueReason, workingHere } from "./live";

export type ListGroupId = "waiting" | "active" | "idle" | "done" | "archived";

/**
 * The list's groups. "idle" now only holds paused threads and reads 已暂停 (the id stays "idle"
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
  /** A reminder the user set fired. */
  | "reminded"
  /** In review and waiting for the user's acceptance (merge_policy manual, or a merge failed). */
  | "acceptance"
  /** An open card (question or approval) for the user, or status waiting. */
  | "asking"
  /** Running, nobody working and nothing open, the plan done (or none): the lead's round ended and awaits wrap-up. */
  | "idle"
  /** Running, nothing open and nothing to wake the lead, the plan still open: the platform reminds the lead to go on (stall_nudged_at). */
  | "lead_idle"
  /** As lead_idle, but the lead did not move after the reminder (stalled_at): the user has to push it. */
  | "stalled"
  /** A session (solo): its employee finished a round and stopped, no card open: 已完成, waiting for the user to confirm it is solved (or to go on). */
  | "finished"
  /** A session (solo) the user confirmed solved (status done): 已解决. */
  | "resolved"
  | "queued"
  /** Running and someone works for this thread right now. */
  | "working"
  /** Running, nobody working here, but small tasks are still open (to be claimed, claimed, in review or merging; or the member is busy elsewhere). */
  | "tasks"
  /** Running, nobody working here, but sub-agent runs the lead spawned are still going (queued, starting, running or interrupted). */
  | "runs"
  /** Running, merge_branch is merging or waiting on CI. */
  | "merging"
  /** Running, the lead has an active, enabled scheduled wake-up. */
  | "scheduled"
  /** Running, nothing else going, the lead's session still runs background tasks (run_in_background): their end wakes it by itself. */
  | "bg_tasks"
  /** Running, nothing else going, and the lead has not said anything yet: it is reading the brief. */
  | "reading"
  /** Running, nothing else going, the lead's session waits for a free slot on its node. */
  | "lead_queued"
  /** Running, nothing else going, the lead waits on someone other than the user (a card to the coordinator, a task in review). */
  | "lead_waiting"
  /** Running, nothing else going, the lead's node is offline or its session crashed: nothing moves until the user looks. */
  | "lead_down"
  /** In review under merge_policy pr / auto: the platform waits on the PR's checks by itself. */
  | "checks"
  /** The work is done (finish_ready_at set): the platform reminded the lead, who writes the final report and finishes it. */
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

/**
 * A thread in review waits on the user only for an acceptance (merge_policy manual) or after a
 * merge failed; under pr and auto the platform waits on the PR's checks by itself (as the server's
 * counts.waiting does).
 */
export const awaitsAcceptance = (t: Pick<ThreadView, "status" | "merge_policy" | "merge_error">): boolean =>
  t.status === "review" && (t.merge_policy === "manual" || Boolean(t.merge_error));

export const REVIEW_LINE: Record<ThreadView["merge_policy"], string> = { pr: $t("等检查通过"), auto: $t("检查通过后自动合并"), manual: $t("等你验收") };

/** The review line, plus the small tasks and sub-agent runs that still hold the thread's end (they keep it in review after the checks pass). */
export function reviewLine(t: Pick<ThreadView, "merge_policy" | "counts"> & { pr_state?: string | null }): string {
  const line = t.pr_state === "merged" ? $t("已合并，等组长收尾") : (REVIEW_LINE[t.merge_policy] ?? REVIEW_LINE.pr);
  const work = openWork(t);
  return work ? $t("{line}，还有 {work}没结束", { line, work }) : line;
}

/** The small tasks and sub-agent runs still open, named ("" when none; server core/phase.go openWork). */
export function openWork(t: Pick<ThreadView, "counts">): string {
  const tasks = openTasks(t);
  const runs = openRuns(t);
  const parts = [tasks > 0 ? $t("{n} 个旧任务", { n: tasks }) : "", runs > 0 ? $t("{n} 个子代理", { n: runs }) : ""];
  return parts.filter(Boolean).join($t("、"));
}

/** Small tasks not finished yet (older servers without tasks_open: everything not done). */
export const openTasks = (t: Pick<ThreadView, "counts">): number => t.counts.tasks_open ?? Math.max(0, t.counts.tasks_total - t.counts.tasks_done);

/** Sub-agent runs not in a final state (older servers without runs_open: none). */
export const openRuns = (t: Pick<ThreadView, "counts">): number => t.counts.runs_open ?? 0;

/** Active, enabled schedules targeting the thread's lead (older servers without schedules_open: none). */
export const openSchedules = (t: Pick<ThreadView, "counts">): number => t.counts.schedules_open ?? 0;

/** Merge queue entries still running or waiting on CI (older servers without merges_open: none). */
export const openMerges = (t: Pick<ThreadView, "counts">): number => t.counts.merges_open ?? 0;

const PAUSE_REASONS: Record<string, string> = { user: $t("已暂停"), rate_limit: $t("Claude 使用限额用完，已暂停") };

export function pauseLine(reason: string): string {
  if (!reason) return $t("已暂停");
  return PAUSE_REASONS[reason] ?? $t("已暂停：{reason}", { reason });
}

export type PhaseInput = Pick<
  ThreadView,
  "no" | "status" | "members" | "counts" | "merge_policy" | "merge_error" | "queue_position" | "pause_reason" | "pr_number" | "reminded_at" | "lead_last" | "finish_ready_at" | "stalled_at" | "lead_background_tasks"
> & { pr_state?: string | null; solo?: boolean };

/** The states in which a thread whose work is done waits for its lead to finish it (server core/phase.go). */
const FINISHABLE = new Set<ThreadView["status"]>(["running", "waiting", "review"]);

/**
 * Why the lead cannot move until the user looks (offline, crashed, or queued with no node that has
 * its runtime logged in: server core/phase.go no_runtime); null when it can.
 */
function leadDownNote(lead: ThreadView["members"][number] | undefined): string | null {
  switch (lead?.status?.state) {
    case "offline":
      return $t("组长离线：节点不在线，节点上线后才能继续");
    case "broken":
      return $t("组长的会话出错了，需要你看一下");
    case "queued":
      return lead && queueReason(lead) ? $t("组长排队中：{lead}", { lead: queueReason(lead) }) : null;
  }
  return null;
}

const phase = (id: PhaseId, group: ListGroupId, mark: RowMark, note: string, label: string = MARK_LABEL[mark]): ThreadPhase => ({ id, group, mark, label, note });

/**
 * The thread's state. In order: archived; a fired reminder; done / failed; waiting on the user
 * (acceptance, an open card, or one the caller knows about in `waiting`); the work done and the lead
 * reminded to finish (finish_ready_at, not sessions; 进行中: only the lead, the user or the
 * coordinator end a thread — unless the lead is down, then 等你处理); status waiting; queued;
 * paused; review under pr / auto (进行中, waiting on checks); running with someone working here
 * (进行中); running with small tasks still open (进行中, members handle them); running with
 * sub-agent runs still going (进行中: the lead's turn ended after spawn_agent); running with an
 * active merge / CI check or a scheduled wake-up for the lead (进行中); then, with nothing else
 * going, by the lead's own state: offline or crashed (等你处理: nothing moves until the user looks
 * at the node), queued for a slot (进行中: it comes up by itself), waiting on someone else
 * (进行中); it waits in background tasks (进行中: their end wakes it, the platform does not remind
 * it); it has not spoken yet (进行中: reading the brief); else its round ended with nothing
 * running: 等组长收尾 with the plan done, 进行中 while the plan is open (the platform reminds the
 * lead), 等你处理 once it stayed stopped after the reminder (stalled_at; server core/phase.go).
 * A session (solo) reads 已完成 instead when its round ended, and 已解决 when done.
 */
export function threadPhase(t: PhaseInput, waiting?: Map<number, QuestionView>): ThreadPhase {
  if (t.status === "archived") return phase("archived", "archived", "archived", "");
  if (t.reminded_at) return phase("reminded", "waiting", "wait", $t("提醒时间到了，等你处理"));
  if (t.status === "done") return t.solo ? phase("resolved", "done", "resolved", "") : phase("done", "done", "done", "");
  if (t.status === "failed") return phase("failed", "done", "failed", "");
  if (awaitsAcceptance(t)) return phase("acceptance", "waiting", "wait", t.merge_error ? $t("合并失败，等你处理") : $t("等你验收"), $t("待验收"));
  const card = t.counts.waiting > 0 || Boolean(waiting?.has(t.no));
  const lead = t.members.find((m) => m.tier === "lead");
  const down = leadDownNote(lead);
  if (!card && !t.solo && t.finish_ready_at && FINISHABLE.has(t.status)) {
    return down ? phase("lead_down", "waiting", "wait", down) : phase("finishing", "active", "working", $t("工作已完成，等组长写最终汇报并收尾"));
  }
  if (t.status === "waiting" || card) return phase("asking", "waiting", "wait", liveLine(t) || $t("等你处理"));
  if (t.status === "queued") return phase("queued", "active", "queued", t.queue_position ? $t("排队中，前面还有 {queue_position} 个", { queue_position: t.queue_position }) : $t("排队等节点"));
  if (t.status === "paused") return phase("paused", "idle", "paused", pauseLine(t.pause_reason));
  if (t.status === "review") return phase("checks", "active", "working", reviewLine(t));
  if (t.members.some(workingHere)) return phase("working", "active", "working", liveLine(t) || $t("进行中"));
  if (openTasks(t) > 0) return phase("tasks", "active", "working", $t("等成员处理旧任务"));
  if (openRuns(t) > 0) return phase("runs", "active", "working", $t("等子代理完成（{n} 个在跑）", { n: openRuns(t) }));
  if (openMerges(t) > 0) return phase("merging", "active", "working", $t("等 CI / 合并"));
  if (openSchedules(t) > 0) return phase("scheduled", "active", "working", $t("组长在等定时唤醒"));
  if (down) return phase("lead_down", "waiting", "wait", down);
  switch (lead?.status?.state) {
    case "queued":
      return phase("lead_queued", "active", "queued", $t("等组长上线（节点工位已满，排队中）"));
    case "waiting":
    case "raising_hand":
      return phase("lead_waiting", "active", "working", $t("组长在等别人回复"));
  }
  // A session's employee is not in a turn and nothing waits for the user's answer: the round is
  // over — replied, stopped by the user or ended without a reply — so 已完成 (not 等你处理); the
  // user confirms it solved or goes on. Same rule as the sidebar (server sessionStatusCol) and
  // core.PhaseOf.
  if (t.solo) return phase("finished", "done", "finished", $t("做完了，等你确认是否解决"));
  if ((t.lead_background_tasks ?? 0) > 0) return phase("bg_tasks", "active", "working", $t("组长在等后台命令，结束后会自动继续"));
  if (!t.lead_last) return phase("reading", "active", "working", $t("组长正在阅读任务"));
  if (!planOpen(t)) return phase("idle", "active", "idle", $t("组长这一轮做完了，等它收尾"));
  if (t.stalled_at) return phase("stalled", "waiting", "wait", $t("组长停下了，计划还没完成，需要你发条消息推一下"));
  return phase("lead_idle", "active", "working", $t("组长暂停了一下，平台会提醒它继续"));
}

/** Main tasks not done yet (server ThreadCounts.PlanOpen). */
const planOpen = (t: Pick<ThreadView, "counts">): boolean => t.counts.main_done < t.counts.main_total;

/** The quiet line at the bottom of a thread's chat while it is going (null when there is nothing to say). */
export function phaseLine(t: PhaseInput): { text: string; spin: boolean } | null {
  const p = threadPhase(t);
  const lead = t.members.find((m) => m.tier === "lead");
  const leadLine = (): { text: string; spin: boolean } | null => {
    if (lead && isWaking(lead)) return { text: $t("正在唤醒组长…"), spin: true };
    if (lead && isWorking(lead)) return { text: $t("组长正在回复…"), spin: true };
    return null;
  };
  switch (p.id) {
    case "paused":
      return { text: t.solo ? $t("会话已暂停") : $t("任务已暂停"), spin: false };
    case "queued":
      return { text: $t("排队中，等节点空出来"), spin: true };
    case "working":
      return leadLine() ?? { text: $t("成员正在干活…"), spin: true };
    case "tasks":
    case "runs":
    case "merging":
    case "scheduled":
    case "bg_tasks":
    case "lead_waiting":
      return { text: p.note, spin: true };
    case "reading":
      return { text: $t("组长正在阅读任务…"), spin: true };
    case "lead_queued":
      return { text: p.note, spin: true };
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
      // The cards show in the chat themselves; only say something while the lead is still going.
      return t.status === "running" || t.status === "waiting" ? leadLine() : null;
    default:
      return null;
  }
}
