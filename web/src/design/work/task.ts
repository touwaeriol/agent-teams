// 任务页要说清的事：现在什么状态、为什么、接下来谁动；目标、所属里程碑、交付方式。只读任务自己的字段，不取聊天内容。
import type { ThreadView } from "@/api/views";
import { awaitsAcceptance, threadPhase, type PhaseId } from "@/lib/phase";
import { currentStep, mainProgress, threadNodes } from "@/lib/threadList";
import { DELIVERY, flowDelivery, planOf, taskDelivery, taskFlow, type Delivery, type Milestone } from "../plan";

export type TaskTone = "wait" | "doing" | "review" | "done" | "bad" | "quiet";
export const TONE_TEXT: Record<TaskTone, string> = {
  wait: "text-warn",
  doing: "text-info",
  review: "text-[#7A4FD1] dark:text-[#B9A2F5]",
  done: "text-ok",
  bad: "text-bad",
  quiet: "text-muted-foreground",
};
export const TONE_PILL: Record<TaskTone, string> = {
  wait: "bg-warn/10 text-warn",
  doing: "bg-info/10 text-info",
  review: "bg-[#7A4FD1]/10 text-[#7A4FD1] dark:bg-[#B9A2F5]/15 dark:text-[#B9A2F5]",
  done: "bg-ok/10 text-ok",
  bad: "bg-bad/10 text-bad",
  quiet: "bg-raised text-muted-foreground",
};

/** 状态旁边的一个按钮：重新打开、取消归档、继续，或去和组长说。 */
export type TaskAction = { id: "reopen" | "unarchive" | "resume" | "chat"; label: string };
export interface TaskState {
  phase: PhaseId;
  tone: TaskTone;
  label: string;
  spin?: boolean;
  /** 这一行的名字：卡点、正在做、结果、原因、进展。 */
  key: string;
  text: string;
  /** 补一句：谁会接着做，要不要你管。 */
  note?: string;
  /** 列表里的一行话。 */
  short: string;
  action?: TaskAction;
}

const resultOf = (t: ThreadView, empty: string) => t.summary || (t.pr_state === "merged" && t.pr_number ? `PR #${t.pr_number} 已合并` : empty);

function stepText(t: ThreadView): string {
  const p = mainProgress(t);
  const cur = currentStep(t.main_tasks);
  if (!cur) return "";
  return p ? `第 ${t.main_tasks.indexOf(cur) + 1}/${t.main_tasks.length} 步：${cur.title}` : cur.title;
}

function left(t: ThreadView): number {
  return Math.max(0, t.counts.main_total - t.counts.main_done);
}

/** 任务现在的状态，页面和列表都用这一份。 */
export function taskState(t: ThreadView): TaskState {
  const p = threadPhase(t);
  const make = (tone: TaskTone, label: string, key: string, text: string, more: Partial<TaskState> = {}): TaskState => ({ phase: p.id, tone, label, key, text, short: text, ...more });
  const step = stepText(t);
  switch (p.id) {
    case "archived":
      return make("quiet", "已归档", "结果", resultOf(t, "归档前没有留下结论"), { note: "归档后不再继续，对话和交付物都还在。", action: { id: "unarchive", label: "取消归档" } });
    case "done":
    case "resolved":
    case "finished":
      return make("done", "已完成", "结果", resultOf(t, "已完成"), { action: { id: "reopen", label: "重新打开" } });
    case "failed":
      return make("bad", "失败", "原因", resultOf(t, "没有留下原因"), { note: "重新打开后，组长会接着做。也可以直接告诉组长换个做法。", action: { id: "reopen", label: "重新打开" } });
    case "paused":
      return make("quiet", "已暂停", "原因", t.pause_reason && t.pause_reason !== "user" ? p.note : "你暂停了它", { note: step ? `停在${step}` : undefined, action: { id: "resume", label: "继续" } });
    case "acceptance":
      return t.merge_error
        ? make("bad", "合并失败", "卡点", t.merge_error, { note: "可以重试，或者让组长先处理。" })
        : make("review", "等你验收", "结果", resultOf(t, t.pr_number ? `PR #${t.pr_number} 已准备好` : "做完了"), { note: "你通过后才会合并。" });
    case "asking":
      return make("wait", "等你处理", "卡点", t.counts.approvals_open ? "有一条操作要你批准" : "组长有问题要你定", { note: step ? `停在${step}` : undefined, short: "在等你处理" });
    case "reminded":
      return make("wait", "等你处理", "卡点", "你设的提醒到点了");
    case "stalled":
      return make("wait", "组长停下了", "卡点", `平台提醒过，组长还是没有继续，剩 ${left(t)} 步没做完`, { note: "跟组长说一句，它就会接着做。", short: "组长停下了，要你推一下", action: { id: "chat", label: "跟组长说" } });
    case "lead_down":
      return make("wait", "做不下去", "卡点", p.note);
    case "queued":
    case "lead_queued":
      return make("quiet", "排队中", "进展", p.note, { note: "轮到它会自动开始，不用管。" });
    case "checks":
      return make("doing", "进行中", "正在做", t.pr_number ? `PR #${t.pr_number} ${p.note}` : p.note, { spin: true, note: "检查通过后平台会接着处理，不用管。" });
    case "idle":
    case "finishing":
      return make("doing", "快做完了", "正在做", "步骤都做完了，组长在写结论", { spin: p.id === "finishing" });
  }
  const waitingOn = ["runs", "merging", "scheduled", "bg_tasks", "lead_waiting", "lead_idle"].includes(p.id) ? p.note : undefined;
  return make("doing", "进行中", "正在做", step || p.note, { spin: true, note: step ? waitingOn : undefined });
}

/** 虚构的“一句话目标”（真做时由统筹开任务时写）；没有就取任务说明的第一句正文。 */
const GOALS: Record<number, string> = {
  15: "正式环境能访问，跑通一次从提需求到合并的完整流程。",
  14: "新访客 10 秒内看懂产品是做什么的，手机上也好看。",
  12: "提问和权限请求都能在网页上直接点，员工之间能互相发消息。",
  11: "项目可以置顶、重命名、归档和删除，不用再去设置里找。",
  10: "新建项目时直接搜索选仓库和分支，不用手填。",
  9: "点一次授权就能选到自己的仓库。",
  6: "把一次检查的时间从 9 分钟降到 4 分钟以内。",
};
export function goalOf(t: ThreadView): string {
  if (t.project_id === "p1" && GOALS[t.no]) return GOALS[t.no];
  const line = t.brief.split("\n").map((l) => l.trim()).find((l) => l && !/^(#|[-*>|`]|\d+\.)/.test(l));
  const plain = (line ?? "").replace(/[*_`]/g, "");
  return plain.length > 90 ? `${plain.slice(0, 90)}…` : plain;
}

export const milestoneOf = (pid: string, no: number): Milestone | undefined => planOf(pid).milestones.find((m) => m.threads.includes(no));

/** 流程图里没写交付方式时的演示默认值，按流程名。 */
const BY_NAME: Record<string, Delivery> = { 功能开发: "manual", 缺陷修复: "auto", 调研排查: "report" };
const PROJECT_DEFAULT: Record<string, Delivery> = { pr: "pr", auto: "auto", manual: "manual" };

export interface TaskDeliveryInfo {
  mode: Delivery;
  label: string;
  /** 按谁的：这个任务单独改的、流程、项目默认。 */
  from: string;
  own: boolean;
}
/** 这个任务怎么交付：单独改过的 > 流程图里写的 > 项目默认。`flowIds` 是流程名到 id 的对照（flowDelivery 用 id 作键）。 */
export function deliveryOf(t: Pick<ThreadView, "no" | "merge_policy">, flowIds: Record<string, string> = {}): TaskDeliveryInfo {
  const flow = taskFlow[t.no];
  const own = taskDelivery[t.no];
  if (own && own !== "follow") return { mode: own, label: DELIVERY[own].label, from: "只改了这个任务", own: true };
  const byFlow = flow ? (flowDelivery[flowIds[flow]] ?? flowDelivery[flow] ?? BY_NAME[flow] ?? "follow") : "follow";
  if (byFlow !== "follow") return { mode: byFlow, label: DELIVERY[byFlow].label, from: `按“${flow}”流程`, own: false };
  const mode = PROJECT_DEFAULT[t.merge_policy] ?? "pr";
  return { mode, label: DELIVERY[mode].label, from: "按项目默认", own: false };
}

/** 有没有节点掉线，给“成员”那一行用。 */
export const nodeText = (t: ThreadView) => threadNodes(t).label;

/** 演示用：?state=… 把当前任务摆成某个状态，方便截图。 */
export const DEMO_STATES = ["done", "failed", "stalled", "review", "merge_failed", "paused", "archived", "queued"] as const;
export type DemoState = (typeof DEMO_STATES)[number];
export function demoThread(t: ThreadView, state: unknown): ThreadView {
  if (!DEMO_STATES.includes(state as DemoState)) return t;
  const quiet = t.members.map((m) => ({ ...m, status: m.status ? { ...m.status, state: "idle" as const, bubble: "", substate: "" } : m.status }));
  const base = { ...t, members: quiet, reminded_at: null, stalled_at: null, finish_ready_at: null, merge_error: null, lead_background_tasks: 0, lead_last: t.lead_last ?? { text: "收到。", at: t.updated_at }, counts: { ...t.counts, waiting: 0, questions_open: 0, approvals_open: 0, tasks_open: 0, runs_open: 0, schedules_open: 0, merges_open: 0 } } as ThreadView;
  const steps = (status: "done" | "failed") => ({
    main_tasks: t.main_tasks.map((s) => ({ ...s, status: (status === "done" || s.status === "done" ? "done" : s.status === "doing" ? status : s.status) as typeof s.status })),
    counts: { ...base.counts, main_done: status === "done" ? base.counts.main_total : base.counts.main_done },
  });
  const pr = { pr_number: t.pr_number ?? 42, pr_url: t.pr_url ?? "https://github.com/example/console/pull/42" };
  const PATCH: Record<DemoState, Partial<ThreadView>> = {
    done: { status: "done", ...pr, pr_state: "merged", summary: "网页上能直接回答提问、批准权限，员工之间能互相发消息。真实节点跑通，PR 已合并。", ...steps("done") },
    failed: { status: "failed", summary: "前端依赖和现有构建冲突，重试两次都没通过。", ...steps("failed") },
    stalled: { status: "running", stalled_at: new Date().toISOString() },
    review: { status: "review", merge_policy: "manual", ...pr, pr_state: "open", summary: "提问和权限请求都能在网页上直接点了。检查 248 项全部通过。", ...steps("done") },
    merge_failed: { status: "review", merge_policy: "manual", ...pr, pr_state: "open", merge_error: "和主分支有冲突：web/src/cards.tsx", summary: "提问和权限请求都能在网页上直接点了。", ...steps("done") },
    paused: { status: "paused", pause_reason: "user" },
    archived: { status: "archived", summary: "网页卡片已上线，剩下的联调并到了别的任务。" },
    queued: { status: "queued", queue_position: 2, main_tasks: [], counts: { ...base.counts, main_total: 0, main_done: 0 } },
  };
  return { ...base, ...PATCH[state as DemoState] };
}
/** 等你验收也算“等你”，给计数用。 */
export const needsAcceptance = awaitsAcceptance;
