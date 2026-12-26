// 项目设置 dialog helpers (pure): lead timeouts, usage rows.
import { $t } from "@/i18n";
import type { ProjectUpdate, ProjectUsage, ProjectView, RoleView } from "@/api/views";
import type { RepoRef } from "@/components/app/repo/repo";
import type { AgentPick } from "@/lib/agentPick";
import { personName } from "@/lib/people";

export const LEAD_TIMEOUTS = [60, 120, 300, 600];

export function leadTimeoutLabel(seconds: number): string {
  return seconds % 60 === 0 ? $t("{n} 分钟", { n: seconds / 60 }) : $t("{seconds} 秒", { seconds });
}

export function repoRefs(project: Pick<ProjectView, "repos">): RepoRef[] {
  return (project.repos ?? []).map((r) => ({ repo: r.repo, git_connection_id: r.git_connection_id ?? null, ...(r.git_repo_id ? { git_repo_id: r.git_repo_id } : {}), ...(r.base_branch ? { base_branch: r.base_branch } : {}) }));
}

/** Text-box commit rule: unchanged → nothing; a required field left empty → put the saved value back. */
export function inlineCommit(text: string, saved: string, required: boolean): { save?: string; reset?: boolean } {
  if (text === saved) return {};
  if (required && !text.trim()) return { reset: true };
  return { save: text };
}

type Tokens = { input: number; output: number; cache_read: number; cache_write: number };
export type UsageRow = { key: string; name: string; cost: number; tokens: Tokens };

/** Input tokens include cache reads and writes. */
export const inputTokens = (t: Tokens): number => t.input + t.cache_read + t.cache_write;

export function threadRows(u: Pick<ProjectUsage, "by_thread">): UsageRow[] {
  return (u.by_thread ?? []).map((t) => ({ key: String(t.thread_no ?? "c"), name: t.thread_no ? `#${t.thread_no} ${t.title}` : $t("项目统筹"), cost: t.cost_usd, tokens: t.tokens }));
}

export function employeeRows(u: Pick<ProjectUsage, "by_employee">): UsageRow[] {
  return (u.by_employee ?? []).map((e) => ({ key: `${e.thread_no ?? "c"}-${e.employee}`, name: e.thread_no ? `${e.employee} · #${e.thread_no}` : personName(e.employee), cost: e.cost_usd, tokens: e.tokens }));
}

/**
 * The project as a change leaves it, shown before the server answers. The goal, the instructions and the repositories
 * have their own 保存 and wait for the answer: a refused save must leave their draft as it was typed.
 */
export function withUpdate(p: ProjectView, u: ProjectUpdate): ProjectView {
  const { goal: _goal, context: _context, repos: _repos, delivery, coordinator_pick, lead_pick, ...rest } = u;
  const { gates, ci, ...ways } = delivery ?? {};
  return {
    ...p,
    ...rest,
    delivery: { ...p.delivery, ...ways, gates: { ...p.delivery.gates, ...gates }, ci: { ...p.delivery.ci, ...ci } },
    coordinator_pick: { ...p.coordinator_pick, ...(coordinator_pick as Partial<AgentPick>) },
    lead_pick: { ...p.lead_pick, ...(lead_pick as Partial<AgentPick>) },
  };
}

/** The member roles a project can leave out (the coordinator and the lead are always there). */
export const memberRoles = <R extends Pick<RoleView, "tier">>(roles: R[]): R[] => roles.filter((r) => r.tier === "member");

/** roles_disabled after switching one role; roles that are gone are dropped (the server refuses them). */
export function toggleRoleOff(off: string[], role: string, on: boolean, known: string[]): string[] {
  const kept = off.filter((r) => r !== role && known.includes(r));
  return on ? kept : [...kept, role];
}
