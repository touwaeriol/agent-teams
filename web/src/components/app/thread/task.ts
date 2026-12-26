// Pure presentation rules for a task's detail page (TaskOverview, TaskFacts, TaskDelivery, TaskBrief):
// status & blocker/progress/result from server ThreadView.phase, one-line goal, delivery rule & source, and milestone lookup.
import type { Milestone, MilestoneList, ThreadDelivery, ThreadView } from "@/api/views";
import { $t } from "@/i18n";
import { deliveryLabel, flowDeliveries } from "@/lib/delivery";
import { markdownText } from "@/lib/markdown";
import { ACCEPTANCE_LABEL, awaitsAcceptance, threadPhase, type PhaseId } from "@/lib/phase";
import { leadOf } from "@/lib/present";
import { stepAt, threadNodes } from "@/lib/threadList";

export type TaskTone = "wait" | "doing" | "review" | "done" | "bad" | "quiet";
export const TONE_PILL: Record<TaskTone, string> = {
  wait: "bg-warn/10 text-warn",
  doing: "bg-info/10 text-info",
  review: "bg-review/10 text-review dark:bg-review/15",
  done: "bg-ok/10 text-ok",
  bad: "bg-bad/10 text-bad",
  quiet: "bg-raised text-muted-foreground",
};

export type DeliveryMode = ThreadDelivery["value"];
export const DELIVERY_MODES: DeliveryMode[] = ["manual", "auto", "pr", "report"];
export const DELIVERY_OPTIONS = Object.fromEntries(
  flowDeliveries()
    .filter((c): c is { value: DeliveryMode; label: string; hint: string } => c.value !== "follow")
    .map((c) => [c.value, { label: c.label, hint: c.hint }]),
) as Record<DeliveryMode, { label: string; hint: string }>;

export type TaskAction = { id: "reopen" | "unarchive" | "resume" | "chat" | "nodes"; label: string };
export interface TaskState {
  phase: PhaseId;
  tone: TaskTone;
  label: string;
  spin?: boolean;
  /** Row label in TaskFacts: 卡点, 正在做, 结果, 原因, 进展. */
  key: string;
  text: string;
  /** What the lead wrote as the result, in Markdown (text is the same without its marks). */
  markdown?: string;
  /** Secondary hint: who acts next and whether the user needs to intervene. */
  note?: string;
  short: string;
  action?: TaskAction;
}

const resultOf = (t: ThreadView, empty: string) =>
  markdownText(t.summary) || (t.pr_state === "merged" && t.pr_number ? $t("PR #{no} 已合并", { no: t.pr_number }) : empty);

function stepText(t: ThreadView): string {
  const at = stepAt(t);
  return at?.title ? $t("第 {i}/{total} 步：{title}", { i: at.n, total: at.total, title: at.title }) : "";
}

const stepsLeft = (t: ThreadView): number => Math.max(0, t.counts.main_total - t.counts.main_done);

export function taskState(t: ThreadView): TaskState {
  const p = threadPhase(t);
  const make = (tone: TaskTone, label: string, key: string, text: string, more: Partial<TaskState> = {}): TaskState => ({
    phase: p.id,
    tone,
    label,
    key,
    text,
    short: text,
    ...more,
  });
  const markdown = t.summary.trim() || undefined;
  const step = stepText(t);
  switch (p.id) {
    case "archived":
      return make("quiet", $t("已归档"), $t("结果"), resultOf(t, $t("归档前没有留下结论")), {
        markdown,
        note: $t("归档后不再继续，对话和交付物都还在。"),
        action: { id: "unarchive", label: $t("取消归档") },
      });
    case "done":
    case "resolved":
    case "finished":
      return make("done", $t("已完成"), $t("结果"), resultOf(t, $t("已完成")), {
        markdown,
        action: { id: "reopen", label: $t("重新打开") },
      });
    case "failed":
      return make("bad", $t("失败"), $t("原因"), resultOf(t, $t("没有留下原因")), {
        markdown,
        note: $t("重新打开后，组长会接着做。也可以直接告诉组长换个做法。"),
        action: { id: "reopen", label: $t("重新打开") },
      });
    case "paused":
      return make("quiet", $t("已暂停"), $t("原因"), t.pause_reason && t.pause_reason !== "user" ? p.note : $t("你暂停了它"), {
        note: step ? $t("停在{step}", { step }) : undefined,
        action: { id: "resume", label: $t("继续") },
      });
    case "acceptance":
      return t.merge_error
        ? make("bad", $t("合并失败"), $t("卡点"), t.merge_error, { note: $t("可以重试，或者让组长先处理。") })
        : make("review", ACCEPTANCE_LABEL, $t("结果"), resultOf(t, t.pr_number ? $t("PR #{no} 已准备好", { no: t.pr_number }) : $t("做完了")), {
            markdown,
            note: $t("你通过后才会合并。"),
          });
    case "asking":
      return make("wait", $t("等你处理"), $t("卡点"), t.counts.approvals_open ? $t("有一条操作要你批准") : $t("组长有问题要你定"), {
        note: step ? $t("停在{step}", { step }) : undefined,
        short: $t("在等你处理"),
      });
    case "reminded":
      return make("wait", $t("等你处理"), $t("卡点"), $t("你设的提醒到点了"));
    case "stalled":
      return make("wait", $t("组长停下了"), $t("卡点"), $t("平台提醒过，组长还是没有继续，剩 {n} 步没做完", { n: stepsLeft(t) }), {
        note: $t("跟组长说一句，它就会接着做。"),
        short: $t("组长停下了，要你推一下"),
        action: { id: "chat", label: $t("跟组长说") },
      });
    case "lead_down":
      if (p.group !== "waiting") return make("doing", $t("进行中"), $t("进展"), p.note);
      return make("wait", $t("做不下去"), $t("卡点"), p.note, {
        action: leadOf(t)?.status?.state === "broken" ? { id: "chat", label: $t("跟组长说") } : { id: "nodes", label: $t("去看节点") },
      });
    case "queued":
    case "lead_queued":
      return make("quiet", $t("排队中"), $t("进展"), p.note, { note: $t("轮到它会自动开始，不用管。") });
    case "checks":
      return make("doing", $t("进行中"), $t("正在做"), p.note, {
        spin: true,
        note: t.pr_state === "merged" ? undefined : $t("检查通过后平台会接着处理，不用管。"),
      });
    case "idle":
    case "finishing":
      return make("doing", $t("快做完了"), $t("正在做"), p.note || $t("步骤都做完了，组长在写结论"), { spin: p.id === "finishing" });
  }
  const waitingOn = ["runs", "merging", "scheduled", "bg_tasks", "lead_waiting", "lead_idle"].includes(p.id) ? p.note : undefined;
  return make("doing", $t("进行中"), $t("正在做"), step || p.note, { spin: true, note: step ? waitingOn : undefined });
}

/** One-line task goal (open_thread optional `goal`, falling back to `title` for legacy tasks). */
export const goalOf = (t: Pick<ThreadView, "goal" | "title">): string => t.goal?.trim() || t.title;

export const milestoneOf = (t: Pick<ThreadView, "milestone_id">, list?: MilestoneList | null): Milestone | undefined =>
  t.milestone_id ? list?.items?.find((m) => m.id === t.milestone_id) : undefined;

export interface TaskDeliveryInfo {
  mode: DeliveryMode;
  label: string;
  from: string;
  own: boolean;
  hasFlowRule: boolean;
}

/** Effective delivery mode and where it comes from: server `ThreadView.delivery` (thread override > flow > project default); null from an older server. */
export function deliveryOf(t: Pick<ThreadView, "delivery" | "flows">): TaskDeliveryInfo | null {
  if (!t.delivery) return null;
  const { value: mode, source } = t.delivery;
  const label = deliveryLabel(mode);
  const activeFlows = (t.flows ?? []).filter((f) => f.delivery && f.delivery !== "follow");
  const flowNames = (activeFlows.length ? activeFlows : (t.flows ?? [])).map((f) => f.name).filter(Boolean);
  const hasFlowRule = activeFlows.length > 0;
  if (source === "thread") return { mode, label, from: $t("只改了这个任务"), own: true, hasFlowRule };
  if (source === "flow") {
    const from = flowNames.length ? $t("按“{flow}”流程", { flow: flowNames.join("、") }) : $t("按流程");
    return { mode, label, from, own: false, hasFlowRule };
  }
  return { mode, label, from: $t("按项目默认"), own: false, hasFlowRule };
}

export interface TaskBranchRow {
  key: string;
  repo: string;
  branch: string;
  base: string;
}

/** Repositories where a task branch exists with changes and no pull request was opened. */
export function taskBranchesWithoutPr(t: Pick<ThreadView, "branch" | "repos" | "pr_number">): TaskBranchRow[] {
  if (!t.branch) return [];
  const repos = t.repos ?? [];
  if (t.pr_number && !repos.some((r) => Boolean(r.pr_number))) return [];
  return repos
    .filter((r) => r.branch_created && !r.pr_number)
    .map((r) => ({ key: `branch:${r.repo}`, repo: r.repo, branch: t.branch, base: r.base_branch }));
}

export const nodeText = (t: ThreadView): string => threadNodes(t).label;
export const needsAcceptance = awaitsAcceptance;
