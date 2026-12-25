// Pure helpers & supplementary design-demo data for B block (项目首页、里程碑、观察员、项目列表).
// Does not modify web/src/design/plan.ts so all 4 parallel blocks merge cleanly.
import type { QuestionView, ThreadView } from "@/api/views";
import { planOf, plans, type GoalItem, type Milestone, type ProjectPlan } from "@/design/plan";
import { threadPhase, type ThreadPhase } from "@/lib/phase";
import { approvalCommand, INK, threadKind, threadLook, type Look, type ThreadKind } from "@/lib/present";
import { currentStep, deliverableCount } from "@/lib/threadList";

export type EffectivePlanState = ProjectPlan["state"] | "splitting";

export type TaskFilter = "all" | "doing" | "wait" | "review" | "done";

export const TASK_FILTERS: readonly { id: TaskFilter; label: string; kinds: readonly ThreadKind[] }[] = [
  { id: "all", label: "全部", kinds: [] },
  { id: "doing", label: "进行中", kinds: ["doing", "idle", "queued", "paused"] },
  { id: "wait", label: "等你", kinds: ["wait"] },
  { id: "review", label: "待验收", kinds: ["review"] },
  { id: "done", label: "已完成", kinds: ["done", "failed", "finished", "resolved"] },
];

// Seed supplementary project milestone plans (p2, p3) for the project list demonstration
// without touching plan.ts. Only sets them when not already defined.
export function ensureDemoPlans(): void {
  plans.p2 ??= {
    goal: "统一对外网关鉴权、限流与灰度路由配置。",
    state: "ready",
    milestones: [
      { id: "p2m1", title: "鉴权与密钥轮换", done_when: "支持多租户令牌校验与零停机轮换", status: "done", done_at: "12 月 18 日", threads: [1, 2] },
      { id: "p2m2", title: "按租户限流与灰度路由", done_when: "压测通过并接入监控告警", status: "done", done_at: "12 月 22 日", threads: [3] },
    ],
    attention: [],
    goal_items: [],
    changes: [],
    last_seen: "昨天 19:30",
    checked_at: "08:00",
    digests: [],
    roles_disabled: [],
    observer: true,
    digest: true,
  };
  plans.p3 ??= {
    goal: "支持团队按席位订阅、自动续费对账与客户自助开票。",
    state: "ready",
    milestones: [
      { id: "p3m1", title: "席位下单与支付回调", done_when: "主流支付渠道下单与去重回调跑通", status: "active", threads: [1, 2] },
      { id: "p3m2", title: "到期自动续费", done_when: "到期前扣款、失败重试与提醒邮件可用", status: "todo", threads: [] },
      { id: "p3m3", title: "每日渠道对账", done_when: "差异自动告警并留存对账单", status: "todo", threads: [] },
      { id: "p3m4", title: "客户自助开票", done_when: "抬头税号管理与电子发票下载", status: "todo", threads: [] },
    ],
    attention: [],
    goal_items: [],
    changes: [],
    last_seen: "2 小时前",
    checked_at: "08:00",
    digests: [],
    roles_disabled: [],
    observer: true,
    digest: true,
  };
}

export function getProjectPlan(pid: string): ProjectPlan {
  ensureDemoPlans();
  return planOf(pid);
}

/** Query parameter `?plan=draft|none|splitting|ready` overrides the project's stored state for previewing. */
export function resolvePlanState(rawQuery: unknown, stored: ProjectPlan["state"]): EffectivePlanState {
  if (rawQuery === "draft" || rawQuery === "none" || rawQuery === "splitting" || rawQuery === "ready") return rawQuery;
  return stored;
}

export interface ProjectMilestoneSummary {
  hasMilestones: boolean;
  state: ProjectPlan["state"];
  done: number;
  total: number;
  /** Current active milestone title, or next todo milestone, or "全部完成". */
  currentLabel: string;
  /** "里程碑 1/3 · 审批和验收都能在网页完成" */
  line: string;
  segments: ("done" | "active" | "todo")[];
}

/** Milestone progress summary for ProjectsIndex cards and mobile ProjectList rows. */
export function projectMilestoneSummary(pid: string): ProjectMilestoneSummary {
  const plan = getProjectPlan(pid);
  if (plan.state === "draft") {
    return {
      hasMilestones: false,
      state: "draft",
      done: 0,
      total: plan.milestones.length,
      currentLabel: "等你确认",
      line: plan.milestones.length > 0 ? `里程碑草稿（${plan.milestones.length} 个）· 等你确认` : "里程碑草稿 · 等你确认",
      segments: [],
    };
  }
  const ms = plan.milestones;
  if (plan.state === "none" || ms.length === 0) {
    return {
      hasMilestones: false,
      state: "none",
      done: 0,
      total: 0,
      currentLabel: "",
      line: "还没有里程碑",
      segments: [],
    };
  }
  const done = ms.filter((m) => m.status === "done").length;
  const total = ms.length;
  const active = ms.find((m) => m.status === "active") ?? ms.find((m) => m.status === "todo");
  const currentLabel = done === total ? "全部完成" : active ? active.title : "进行中";
  return {
    hasMilestones: true,
    state: plan.state,
    done,
    total,
    currentLabel,
    line: `里程碑 ${done}/${total} · ${currentLabel}`,
    segments: ms.map((m) => m.status),
  };
}

export function matchesTaskFilter(t: ThreadView, filter: TaskFilter, waiting?: Map<number, QuestionView>): boolean {
  if (t.status === "archived") return false;
  if (filter === "all") return true;
  const spec = TASK_FILTERS.find((f) => f.id === filter);
  if (!spec || spec.kinds.length === 0) return true;
  // Derive kind via threadPhase (taking waiting map into account when present).
  const kind = waiting?.has(t.no) && t.status !== "done" && t.status !== "failed" ? "wait" : threadKind(t);
  return spec.kinds.includes(kind);
}

export function countForFilter(threads: ThreadView[], filter: TaskFilter, waiting?: Map<number, QuestionView>): number {
  return threads.filter((t) => matchesTaskFilter(t, filter, waiting)).length;
}

export interface StructuredTaskLine {
  phase: ThreadPhase;
  look: Look;
  /** Structured progress: "第 n/m 步：当前步骤", blocker reason, or final result. NEVER lead chat text. */
  text: string;
  tone: "normal" | "warn" | "bad" | "done";
  prNumber: number | null;
  deliverables: number;
}

function stepPrefix(t: ThreadView): string {
  if (t.main_tasks.length > 0) {
    const cur = currentStep(t.main_tasks);
    if (cur) {
      const idx = t.main_tasks.indexOf(cur) + 1;
      return `第 ${idx}/${t.main_tasks.length} 步`;
    }
    return `${t.main_tasks.length}/${t.main_tasks.length} 步已完成`;
  }
  if (t.counts.main_total > 0) {
    if (t.counts.main_done < t.counts.main_total) {
      return `第 ${t.counts.main_done + 1}/${t.counts.main_total} 步`;
    }
    return `${t.counts.main_done}/${t.counts.main_total} 步已完成`;
  }
  return "";
}

/**
 * Computes structured task row details strictly from `lib/phase.ts` (`threadPhase`) and `main_tasks`,
 * without ever reading `lead_last.text` or `brief`.
 */
export function structuredTaskInfo(
  t: ThreadView,
  waitingMap?: Map<number, QuestionView>,
  extraDeliverables = 0,
): StructuredTaskLine {
  const phase = threadPhase(t, waitingMap);
  const baseLook = threadLook(t);
  const look: Look = phase.group === "waiting" && phase.id === "asking" ? { tone: INK.wait, label: "等你处理" } : baseLook;
  const openQ = waitingMap?.get(t.no);
  const deliverables = Math.max(deliverableCount(t), extraDeliverables);
  const prNumber = t.pr_number;

  // 1. Completed / resolved
  if (phase.id === "done" || phase.id === "finished" || phase.id === "resolved") {
    const prPart = prNumber ? (t.pr_state === "open" ? `已提交 PR #${prNumber}` : `已合并 PR #${prNumber}`) : "";
    const sum = t.summary.trim();
    const text = prPart && sum ? `${prPart} · ${sum}` : prPart || sum || "已完成";
    return { phase, look: { tone: INK.done, label: "已完成" }, text, tone: "done", prNumber, deliverables };
  }

  // 2. Failed
  if (phase.id === "failed") {
    const text = t.summary.trim() || "执行失败";
    return { phase, look: { tone: INK.bad, label: "失败" }, text, tone: "bad", prNumber, deliverables };
  }

  // 3. Blocker / waiting on user (derived from threadPhase + open question/review)
  if (phase.group === "waiting") {
    const prefix = stepPrefix(t);
    let reason = phase.note || "等你处理";
    if (phase.id === "acceptance") {
      reason = t.merge_error
        ? prNumber
          ? `PR #${prNumber} 合并失败，等你处理`
          : "合并失败，等你处理"
        : prNumber
          ? `PR #${prNumber} 等你验收`
          : "等你验收";
    } else if (openQ) {
      reason = openQ.kind === "approval" ? `等你批准：${approvalCommand(openQ)}` : `等你回答：${openQ.text}`;
    }
    const text = prefix && phase.id !== "acceptance" ? `${prefix} · ${reason}` : reason;
    return {
      phase,
      look: phase.id === "acceptance" ? { tone: INK.review, label: "待验收" } : { tone: INK.wait, label: phase.label },
      text,
      tone: "warn",
      prNumber,
      deliverables,
    };
  }

  // 4. Active / queued / paused / idle: "第 n/m 步：当前步骤" + phase.note
  if (t.main_tasks.length > 0) {
    const cur = currentStep(t.main_tasks);
    if (cur) {
      const idx = t.main_tasks.indexOf(cur) + 1;
      return { phase, look, text: `第 ${idx}/${t.main_tasks.length} 步：${cur.title}`, tone: "normal", prNumber, deliverables };
    }
    const note = phase.note || "已完成全部步骤";
    return { phase, look, text: `${t.main_tasks.length}/${t.main_tasks.length} 步已完成 · ${note}`, tone: "normal", prNumber, deliverables };
  }

  if (t.counts.main_total > 0) {
    const prefix = stepPrefix(t);
    const note = phase.note || look.label;
    return { phase, look, text: `${prefix}：${note}`, tone: "normal", prNumber, deliverables };
  }

  return { phase, look, text: phase.note || look.label, tone: "normal", prNumber, deliverables };
}

/** Top one-sentence status summary for Overview.vue. */
export function overviewStatusParts(
  plan: ProjectPlan,
  state: EffectivePlanState,
  threads: ThreadView[],
  waitingTotal: number,
): { lead: string; waitingText: string; hasWaiting: boolean } {
  const live = threads.filter((t) => t.status !== "archived");
  const waitingText = waitingTotal > 0 ? `有 ${waitingTotal} 件事等你` : "现在没有等你处理的事";
  const hasWaiting = waitingTotal > 0;

  if (state === "splitting") {
    return { lead: "统筹正在按你的目标拆解里程碑，拆好后会推送请你确认", waitingText: "", hasWaiting: false };
  }
  if (state === "draft") {
    return {
      lead: `统筹拆好了 ${plan.milestones.length || 3} 个里程碑，等你确认后开工`,
      waitingText: hasWaiting ? waitingText : "",
      hasWaiting,
    };
  }
  if (state === "none" || plan.milestones.length === 0) {
    const done = live.filter((t) => {
      const id = threadPhase(t).id;
      return id === "done" || id === "finished" || id === "resolved";
    }).length;
    const active = live.length - done;
    return { lead: `${active} 个任务正在推进，已完成 ${done} 个`, waitingText, hasWaiting };
  }

  const total = plan.milestones.length;
  const done = plan.milestones.filter((m) => m.status === "done").length;
  const active = plan.milestones.find((m) => m.status === "active") ?? plan.milestones.find((m) => m.status === "todo");
  const doingPart = done === total ? "全部里程碑已完成" : active ? `正在做「${active.title}」` : "";
  const lead = [`${total} 个里程碑完成了 ${done} 个`, doingPart].filter(Boolean).join("，");
  return { lead, waitingText, hasWaiting };
}

export interface MilestoneDraftRow {
  key: string;
  id?: string;
  title: string;
  done_when: string;
}

/** Builds editable draft rows from a project's milestones, falling back to sensible defaults when empty. */
export function makeDraftRows(milestones: Milestone[], threads: ThreadView[] = []): MilestoneDraftRow[] {
  if (milestones.length > 0) {
    return milestones.map((m) => ({ key: m.id, id: m.id, title: m.title, done_when: m.done_when }));
  }
  const live = threads.filter((t) => t.status !== "archived");
  if (live.length > 0) {
    return [
      { key: "d1", title: "基础能力与核心链路", done_when: "打通主流程并通过核心验证" },
      { key: "d2", title: "交互完善与联调验收", done_when: "待办与验收闭环顺畅运行" },
      { key: "d3", title: "正式环境上线", done_when: "线上跑通完整流程并稳定运行" },
    ];
  }
  return [{ key: `d-${Date.now()}`, title: "", done_when: "" }];
}

/** Applies edited draft rows back onto `plan.milestones`, preserving existing milestone tasks & status. */
export function applyDraftRows(plan: ProjectPlan, rows: MilestoneDraftRow[]): Milestone[] {
  const byId = new Map(plan.milestones.map((m) => [m.id, m]));
  const trimmed = rows.filter((r) => r.title.trim().length > 0);
  let hasActive = false;
  const next: Milestone[] = trimmed.map((r, idx) => {
    const existing = r.id ? byId.get(r.id) : undefined;
    if (existing) {
      if (existing.status === "active") hasActive = true;
      return { ...existing, title: r.title.trim(), done_when: r.done_when.trim() };
    }
    return {
      id: `m-${Date.now()}-${idx}`,
      title: r.title.trim(),
      done_when: r.done_when.trim(),
      status: "todo" as const,
      threads: [],
    };
  });
  // If none is active and at least one is todo, mark the first todo as active when confirming a fresh draft.
  if (!hasActive) {
    const firstTodo = next.find((m) => m.status === "todo");
    if (firstTodo && next.every((m) => m.status !== "done")) firstTodo.status = "active";
  }
  plan.milestones = next;
  return next;
}

export const GOAL_STATUS_META: Record<GoalItem["status"], { label: string; tone: string }> = {
  done: { label: "已完成", tone: INK.done },
  active: { label: "进行中", tone: INK.doing },
  waiting: { label: "等你决定", tone: INK.wait },
  review: { label: "待验收", tone: INK.review },
  todo: { label: "未开始", tone: INK.gray },
  missing: { label: "没排进计划", tone: INK.bad },
};
