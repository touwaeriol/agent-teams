import type { components } from "@/api/schema";
import type { FeedEntry, Finding, MessageView, Milestone, MilestoneList, ProjectHome, ProjectView, QuestionView, TaskView, ThreadView, WaitingItem } from "@/api/views";
import { trackPane } from "@/lib/layout";

type ContextDetailView = components["schemas"]["ContextDetailView"];

function defaultPhase(t: ThreadView): NonNullable<ThreadView["phase"]> {
  if (t.status === "archived") return { id: "archived", group: "archived", label: "已归档", note: "" };
  if (t.reminded_at) return { id: "reminded", group: "waiting", label: "等你处理", note: "提醒时间到了，等用户处理" };
  if (t.status === "done") {
    return t.solo ? { id: "resolved", group: "done", label: "已解决", note: "用户确认问题已解决" } : { id: "done", group: "done", label: "已完成", note: "" };
  }
  if (t.status === "failed") return { id: "failed", group: "done", label: "失败", note: "" };
  if (t.status === "paused") {
    return { id: "paused", group: "paused", label: "已暂停", note: t.pause_reason === "rate_limit" ? "Claude 使用限额用完，已暂停" : "已暂停" };
  }
  if (t.status === "queued") {
    return { id: "queued", group: "active", label: "排队中", note: t.queue_position ? `排队中，前面还有 ${t.queue_position} 个` : "排队等节点" };
  }
  if (t.status === "review") {
    if (t.delivery?.value === "manual" || t.merge_error) {
      return { id: "acceptance", group: "waiting", label: "等你验收", note: t.merge_error ? `合并没有完成，等用户处理：${t.merge_error}` : "等用户验收" };
    }
    const note = t.pr_state === "merged" ? "已合并，等组长收尾" : t.delivery?.value === "auto" ? "检查通过后自动合并" : "等检查通过";
    return { id: "checks", group: "active", label: "进行中", note };
  }
  if (t.status === "waiting" || t.counts.waiting > 0 || t.counts.questions_open > 0 || t.counts.approvals_open > 0) {
    return { id: "asking", group: "waiting", label: "等你处理", note: "等用户回答" };
  }
  if ((t.counts.tasks_open ?? 0) > 0) return { id: "tasks", group: "active", label: "进行中", note: `等成员处理旧任务（${t.counts.tasks_open} 个未完成）` };
  if ((t.counts.runs_open ?? 0) > 0) return { id: "runs", group: "active", label: "进行中", note: `等子代理完成（${t.counts.runs_open} 个在跑）` };
  return { id: "working", group: "active", label: "进行中", note: "有人在干活" };
}

export function thread(no: number, patch: Partial<ThreadView> = {}): ThreadView {
  const delivery = patch.delivery ?? { value: patch.merge_policy ?? "manual", source: "project" };
  const base: ThreadView = {
    id: `t${no}`, project_id: "p1", no, title: `T${no}`, brief: "brief", status: "running", queue_position: null, pause_reason: "", branch: `thread/${no}`,
    base_branch: "main", pr_number: null, pr_url: null, pr_state: null, merge_error: null, merge_policy: "manual", delivery, summary: "", auto_approve: false, opened_by: "coordinator", members: [], main_tasks: [],
    counts: { waiting: 0, questions_open: 0, approvals_open: 0, tasks_total: 0, tasks_done: 0, tasks_open: 0, main_total: 0, main_done: 0 }, lead_last: null, cost_usd_est: null,
    created_at: "2026-11-14T10:00:00Z", updated_at: "2026-11-14T10:00:00Z", ...patch,
  };
  if (!("phase" in patch)) base.phase = defaultPhase(base);
  return base;
}

export function question(id: string, patch: Partial<QuestionView> = {}): QuestionView {
  return {
    id, conversation_id: "c1", thread_no: 12, asker: "dev-2", task_id: null, audience: "user", kind: "question", text: "?", options: [], detail: {}, blocking: true, answer: null,
    status: "open", decided_by: null, created_at: "2026-11-14T10:00:00Z", answered_at: null, ...patch,
  };
}

export function message(id: string, patch: Partial<MessageView> = {}): MessageView {
  return { id, role: "leader", author: "leader", kind: "chat", content: "hi", meta: {}, created_at: "2026-11-14T10:00:00Z", ...patch };
}

export function task(id: string, patch: Partial<TaskView> = {}): TaskView {
  return {
    id, thread_no: 12, main_task_id: "m1", assignee: "", role: "dev", claimed_by: "", kind: "dev", instruction: `do ${id}\nmore`, status: "pending", depends_on: [],
    parent: "", priority: 0, attempt: 1, summary: "", branch: "", head_sha: "", created_at: "", claimed_at: null, finished_at: null, ...patch,
  };
}

export function project(id: string, patch: Partial<ProjectView> = {}): ProjectView {
  return { id, kind: "project", name: "口袋记账", description: "", goal: "", archived: false, pinned: false, waiting: 0, repos: [], work_mode: "clone", created_at: "2026-11-14T10:00:00Z", updated_at: "2026-11-14T10:00:00Z", ...patch } as ProjectView;
}

export function milestone(id: string, patch: Partial<Milestone> = {}): Milestone {
  return { id, pos: 0, title: `里程碑 ${id}`, done_when: "", status: "todo", tasks_total: 0, tasks_done: 0, done_at: null, created_at: "2026-11-14T10:00:00Z", updated_at: "2026-11-14T10:00:00Z", ...patch };
}

export function milestones(items: Milestone[] = [], state: MilestoneList["state"] = items.length ? "ready" : "none", rev = "r1"): MilestoneList {
  return { items, state, rev } as MilestoneList;
}

export function waitingItem(id: string, patch: Partial<WaitingItem> = {}): WaitingItem {
  return { id, kind: "question", project_id: "p1", project_name: "口袋记账", thread_no: 12, thread_title: "T12", conversation_id: "t12", question_id: id, title: "选哪个？", detail: "等你回答", url: `/projects/p1/threads/12?card=${id}`, at: "2026-11-14T10:00:00Z", ...patch };
}

export function finding(id: string, patch: Partial<Finding> = {}): Finding {
  return { id, title: `提醒 ${id}`, detail: "", severity: "normal", source: "goal", status: "open", thread_no: null, created_at: "2026-11-14T10:00:00Z", updated_at: "2026-11-14T10:00:00Z", ...patch };
}

export function feedEntry(id: number, patch: Partial<FeedEntry> = {}): FeedEntry {
  return { id, kind: "thread_done", project_id: "p1", project_name: "口袋记账", thread_no: 12, title: `变化 ${id}`, detail: "", url: "", created_at: `2026-11-14T10:00:0${id}.123456Z`, ...patch };
}

export function home(patch: Partial<ProjectHome> = {}): ProjectHome {
  return { project: project("p1"), waiting: [], milestones: milestones(), threads: [], changes: { seen_at: null, items: [] }, findings: [], recent_deliverables: [], ...patch } as ProjectHome;
}

/** GET /api/conversations/{cid}/context/detail of a Claude session (the design's numbers, #53). */
export function contextDetail(patch: Partial<ContextDetailView> = {}): ContextDetailView {
  return {
    supported: true, runtime: "claude", session_id: "s_1", state: "active", can_refresh: true, detail: "summary", updated_at: "2026-11-24T10:00:00Z",
    model: "claude-opus-5-5", total_tokens: 77000, max_tokens: 1000000, raw_max_tokens: 1000000, auto_compact: true, auto_compact_threshold: 967000,
    categories: [
      { id: "system_prompt", name: "System prompt", tokens: 3200, kind: "used" },
      { id: "system_tools", name: "System tools", tokens: 16800, kind: "used" },
      { id: "mcp_tools", name: "MCP tools", tokens: 9600, kind: "used" },
      { id: "mcp_instructions", name: "MCP server instructions", tokens: 1100, kind: "used" },
      { id: "memory_files", name: "Memory files", tokens: 2400, kind: "used" },
      { id: "skills", name: "Skills", tokens: 1900, kind: "used" },
      { id: "messages", name: "Messages", tokens: 42000, kind: "used" },
      { id: "autocompact_buffer", name: "Autocompact buffer", tokens: 33000, kind: "buffer" },
      { id: "free_space", name: "Free space", tokens: 890000, kind: "free" },
      { id: "mcp_tools_deferred", name: "MCP tools (deferred)", tokens: 12400, kind: "deferred" },
      { id: "system_tools_deferred", name: "System tools (deferred)", tokens: 8700, kind: "deferred" },
    ],
    mcp_tools: [
      { name: "mcp__platform__publish_file", server: "platform", tokens: 1380, loaded: true },
      { name: "mcp__platform__ask_user", server: "platform", tokens: 1240, loaded: true },
      { name: "mcp__platform__set_status", server: "platform", tokens: 410, loaded: true },
      { name: "mcp__plugin_github_github__create_pull_request_review_comment_with_suggestions", server: "plugin_github_github", tokens: 1580, loaded: true },
      { name: "mcp__plugin_github_github__search_code", server: "plugin_github_github", tokens: 1000, loaded: false },
    ],
    mcp_servers: [{ server: "platform", tokens: 1100 }],
    memory_files: [{ path: "/w/CLAUDE.md", type: "Project", tokens: 2400 }],
    skills: [{ name: "design", source: "plugin", tokens: 1900 }],
    ...patch,
  };
}

/** The window the layout sees (lib/layout.ts usePane, the shell's one column): set its size and tell the tracker. */
export function resizeWindow(width: number, height = 900): void {
  Object.defineProperty(window, "innerWidth", { configurable: true, writable: true, value: width });
  Object.defineProperty(window, "innerHeight", { configurable: true, writable: true, value: height });
  trackPane(window);
  window.dispatchEvent(new Event("resize"));
}
